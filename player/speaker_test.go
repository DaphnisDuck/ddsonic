package player

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"

	"github.com/gopxl/beep/v2"
)

// testOutput stands in for oto under the speaker. As the oto player does, it
// reads ahead from the mixer and keeps what it read while the device is
// suspended. Seek empties the queue, as it empties the oto player.
type testOutput struct {
	t         *testing.T
	src       *mixerReader
	queued    []float32 // the left channel of each queued frame
	suspended bool
}

func (o *testOutput) Suspend() error { o.suspended = true; return nil }
func (o *testOutput) Resume() error  { o.suspended = false; return nil }

func (o *testOutput) Seek(int64, int) (int64, error) {
	o.queued = o.queued[:0]
	return 0, nil
}

// readAhead reads frames from the mixer into the queue.
func (o *testOutput) readAhead(frames int) {
	o.t.Helper()
	buf := make([]byte, frames*outputBytesPerFrame)
	if n, err := o.src.Read(buf); err != nil || n != len(buf) {
		o.t.Fatalf("Read = %d, %v, want %d, nil", n, err, len(buf))
	}
	for i := 0; i < len(buf); i += outputBytesPerFrame {
		o.queued = append(o.queued, math.Float32frombits(binary.LittleEndian.Uint32(buf[i:])))
	}
}

// play returns the next frames that the device plays: the queue first, then
// new reads from the mixer.
func (o *testOutput) play(frames int) []float32 {
	o.t.Helper()
	if o.suspended {
		o.t.Fatal("the device plays while it is suspended")
	}
	if missing := frames - len(o.queued); missing > 0 {
		o.readAhead(missing)
	}
	played := o.queued[:frames]
	o.queued = o.queued[frames:]
	return played
}

// useTestOutput puts a suspended testOutput under the speaker until the test
// ends. New suspends the speaker in the same way.
func useTestOutput(t *testing.T) *testOutput {
	t.Helper()
	out := &testOutput{t: t, src: &mixerReader{out: speaker}, suspended: true}
	speaker.device, speaker.queue = out, out
	t.Cleanup(func() {
		speaker.Clear()
		speaker.device, speaker.queue = nil, nil
	})
	return out
}

// levelDecoder streams frames at one level. A negative left streams without
// end.
type levelDecoder struct {
	level float64
	left  int
}

func (d *levelDecoder) Stream(samples [][2]float64) (int, bool) {
	n := len(samples)
	if d.left >= 0 {
		n = min(n, d.left)
		d.left -= n
	}
	for i := range samples[:n] {
		samples[i] = [2]float64{d.level, d.level}
	}
	return n, n > 0
}

func (*levelDecoder) Err() error     { return nil }
func (*levelDecoder) Len() int       { return 0 }
func (*levelDecoder) Position() int  { return 0 }
func (*levelDecoder) Seek(int) error { return nil }
func (*levelDecoder) Close() error   { return nil }

// levelTrack returns a pipeline that plays frames at level.
func levelTrack(level float64, frames int) *trackPipeline {
	d := &levelDecoder{level: level, left: frames}
	return &trackPipeline{decoder: d, stream: d}
}

// After a pause or a stop, the device must not play the samples of the old
// track before a new track. A plain resume plays them, because they continue
// the track. The last samples of a track that played to its end also play.
func TestQueuedSamplesAfterPauseOrStop(t *testing.T) {
	const queued = 64 // frames that the device holds when the action starts
	start := func(t *testing.T, p *Player, tp *trackPipeline) {
		t.Helper()
		if err := p.playPipelineForGeneration(tp, 0); err != nil {
			t.Fatalf("playPipelineForGeneration: %v", err)
		}
	}
	tests := []struct {
		name      string
		oldFrames int // frames of the old track. -1 streams without end
		act       func(t *testing.T, p *Player, next *trackPipeline)
		wantOld   bool // the queued samples of the old track play first
	}{
		{
			name:      "resume after pause",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, _ *trackPipeline) {
				p.TogglePause()
				p.TogglePause()
			},
			wantOld: true,
		},
		{
			name:      "new track after pause",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				p.TogglePause()
				start(t, p, next)
			},
		},
		{
			name:      "new track after stop",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				p.Stop()
				start(t, p, next)
			},
			// ddsonic: Stop lets the device play out what it holds and
			// suspends after (output_ddsonic.go suspendAfterDrain), so a
			// start straight after Stop hears the old track's last frames
			// straight on, as a start while playing does. Once drained,
			// none: TestR12StopDoesNotReplayTheStoppedTrack (#83).
			wantOld: true,
		},
		{
			name:      "new track after pause and stop",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				p.TogglePause()
				p.Stop()
				start(t, p, next)
			},
		},
		{
			name:      "new track after the old track played to its end",
			oldFrames: queued / 2,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				if !p.Drained() {
					t.Fatal("the old track did not drain")
				}
				p.Stop()
				start(t, p, next)
			},
			wantOld: true,
		},
		{
			name:      "new track while playing",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				start(t, p, next)
			},
			wantOld: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := useTestOutput(t)
			p := &Player{sr: 1000, gapless: &gaplessStreamer{}, tapBufferFrames: 4096, suspended: true}
			p.speed.Store(math.Float64bits(1.0))
			start(t, p, levelTrack(0.5, tt.oldFrames))
			out.readAhead(queued) // oto keeps its queue full while it plays

			tt.act(t, p, levelTrack(-0.5, -1))

			played := out.play(2 * queued)
			if gotOld := played[0] > 0; gotOld != tt.wantOld {
				t.Fatalf("the first frame is from the old track: %v, want %v. Frames: %v", gotOld, tt.wantOld, played)
			}
			if tt.wantOld {
				return
			}
			for i, v := range played {
				if v > 0 {
					t.Fatalf("frame %d is from the old track. Frames: %v", i, played)
				}
			}
			if played[len(played)-1] >= 0 {
				t.Fatalf("the new track did not play. Frames: %v", played)
			}
		})
	}
}

// The mixer reader encodes the samples as 32-bit float little-endian stereo
// PCM, clamped to [-1, 1]. The expected values are the IEEE 754 binary32
// encodings of each level, written out by hand: 0.5 is 0x3F000000, 2^-20 is
// 0x35800000, and 0.1 rounds to nearest at 0x3DCCCCCD.
func TestMixerReaderEncodesFloat32(t *testing.T) {
	tests := []struct {
		level float64
		want  uint32
	}{
		{0, 0x00000000},
		{0.5, 0x3F000000},
		{-0.5, 0xBF000000},
		{0.1, 0x3DCCCCCD},
		{0x1p-20, 0x35800000},
		{-0x1p-20, 0xB5800000},
		{1, 0x3F800000},
		{2, 0x3F800000},
		{-2, 0xBF800000},
	}
	for _, tt := range tests {
		out := &audioOutput{}
		out.Play(&levelDecoder{level: tt.level, left: -1})
		buf := make([]byte, 2*8) // two frames of two 4-byte samples
		n, err := (&mixerReader{out: out}).Read(buf)
		if err != nil || n != len(buf) {
			t.Fatalf("level %v: Read = %d, %v, want %d, nil", tt.level, n, err, len(buf))
		}
		for i := 0; i < len(buf); i += 4 {
			if got := binary.LittleEndian.Uint32(buf[i:]); got != tt.want {
				t.Errorf("level %v: sample %d = %#08x, want %#08x", tt.level, i/4, got, tt.want)
			}
		}
	}
}

// A frame is 8 bytes: two float32 samples. The reader takes whole frames
// only, returns every byte it was asked for, and an empty mixer fills them
// with silence, 0.0 in each sample.
func TestMixerReaderFrameAccounting(t *testing.T) {
	for _, size := range []int{3, 4, 12} { // 4: a whole 16-bit stereo frame
		if _, err := (&mixerReader{out: &audioOutput{}}).Read(make([]byte, size)); err == nil {
			t.Errorf("Read of %d bytes, a partial frame: got no error", size)
		}
	}
	for _, frames := range []int{0, 1, 5, 4096} {
		buf := bytes.Repeat([]byte{0xFF}, frames*8)
		n, err := (&mixerReader{out: &audioOutput{}}).Read(buf)
		if err != nil || n != frames*8 {
			t.Fatalf("Read of %d frames = %d, %v, want %d, nil", frames, n, err, frames*8)
		}
		if !bytes.Equal(buf, make([]byte, len(buf))) {
			t.Fatalf("Read of %d frames from an empty mixer: not all bytes are zero", frames)
		}
	}
}

// A non-finite sample never reaches oto. NaN, which has neither sign nor
// size, plays as silence; an infinity saturates as any sample beyond the
// clamp does, +Inf to 1 and -Inf to -1. Only that channel of that frame
// changes: the other channel keeps its own sample.
func TestMixerReaderEncodesNonFiniteSamples(t *testing.T) {
	tests := []struct {
		name  string
		frame [2]float64
		want  [2]uint32
	}{
		{"NaN left", [2]float64{math.NaN(), 0.25}, [2]uint32{0x00000000, 0x3E800000}},
		{"NaN right", [2]float64{0.5, math.NaN()}, [2]uint32{0x3F000000, 0x00000000}},
		{"+Inf left", [2]float64{math.Inf(1), -0.25}, [2]uint32{0x3F800000, 0xBE800000}},
		{"-Inf left", [2]float64{math.Inf(-1), 0x1p-20}, [2]uint32{0xBF800000, 0x35800000}},
		{"+Inf right", [2]float64{-0x1p-20, math.Inf(1)}, [2]uint32{0xB5800000, 0x3F800000}},
		{"-Inf right", [2]float64{0.1, math.Inf(-1)}, [2]uint32{0x3DCCCCCD, 0xBF800000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := &audioOutput{}
			out.Play(beep.StreamerFunc(func(samples [][2]float64) (int, bool) {
				for i := range samples {
					samples[i] = tt.frame
				}
				return len(samples), true
			}))
			buf := make([]byte, 3*8)
			n, err := (&mixerReader{out: out}).Read(buf)
			if err != nil || n != len(buf) {
				t.Fatalf("Read = %d, %v, want %d, nil", n, err, len(buf))
			}
			for i := 0; i < len(buf); i += 4 {
				got := binary.LittleEndian.Uint32(buf[i:])
				if want := tt.want[i/4%2]; got != want {
					t.Errorf("sample %d = %#08x, want %#08x", i/4, got, want)
				}
			}
		})
	}
}

// A native 24-bit WAV reaches the device sample for sample. Beep's WAV
// decoder (v2.1.1) reads the 24-bit integer k as k/2^23, and a float32 has a
// 24-bit significand, so every k/2^23 with |k| <= 2^23 is exact. The
// expected encodings are worked out by hand:
//
//	k = ±1        ±2^-23                          0x34000000 / 0xB4000000
//	k = ±8        ±2^-20                          0x35800000 / 0xB5800000
//	k = 0x123456  1.0001_0001_1010_0010_1011 x 2^-3: exponent 124 (0x7C),
//	              fraction 0x023456<<3 = 0x11A2B0  0x3E11A2B0 / 0xBE11A2B0
//	k = 2^23-1    1 - 2^-23                       0x3F7FFFFE
//	k = -2^23     -1                              0xBF800000
//
// The 16-bit output wrote k/2^23 * 32767 truncated, so every |k| <= 256, the
// low 8 bits of a quiet 24-bit recording, played as zero.
func TestMixerReaderKeepsNative24BitSamples(t *testing.T) {
	frames := [][2]int32{{1, -1}, {8, -8}, {0x123456, -0x123456}, {1<<23 - 1, -1 << 23}}
	want := [][2]uint32{
		{0x34000000, 0xB4000000},
		{0x35800000, 0xB5800000},
		{0x3E11A2B0, 0xBE11A2B0},
		{0x3F7FFFFE, 0xBF800000},
	}
	var data []byte
	for _, f := range frames {
		for _, k := range f {
			data = append(data, byte(k), byte(k>>8), byte(k>>16))
		}
	}
	const rate = 48000
	var h []byte
	h = append(h, "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(36+len(data)))
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 16)
	h = binary.LittleEndian.AppendUint16(h, 1) // PCM
	h = binary.LittleEndian.AppendUint16(h, 2)
	h = binary.LittleEndian.AppendUint32(h, rate)
	h = binary.LittleEndian.AppendUint32(h, rate*6)
	h = binary.LittleEndian.AppendUint16(h, 6)
	h = binary.LittleEndian.AppendUint16(h, 24)
	h = append(h, "data"...)
	h = binary.LittleEndian.AppendUint32(h, uint32(len(data)))

	s, format, err := decodeWithExt(io.NopCloser(bytes.NewReader(append(h, data...))), ".wav", "quiet.wav", rate, 16)
	if err != nil {
		t.Fatalf("decodeWithExt: %v", err)
	}
	defer s.Close()
	if format.Precision != 3 {
		t.Fatalf("decoded precision = %d bytes, want 3", format.Precision)
	}
	out := &audioOutput{}
	out.Play(s)
	buf := make([]byte, len(frames)*8) // four frames of two 4-byte samples
	if n, err := (&mixerReader{out: out}).Read(buf); err != nil || n != len(buf) {
		t.Fatalf("Read = %d, %v, want %d, nil", n, err, len(buf))
	}
	for i, w := range want {
		for c := range 2 {
			if got := binary.LittleEndian.Uint32(buf[i*8+c*4:]); got != w[c] {
				t.Errorf("frame %d channel %d (k = %d) = %#08x, want %#08x", i, c, frames[i][c], got, w[c])
			}
		}
	}
}

// BenchmarkMixerReaderRead reads one chunk of oto's player buffer at the
// default buffer_ms (250ms at 48kHz: 6000 frames) from a playing mixer.
func BenchmarkMixerReaderRead(b *testing.B) {
	const frames = 6000
	out := &audioOutput{}
	out.Play(&levelDecoder{level: 0.25, left: -1})
	r := &mixerReader{out: out}
	buf := make([]byte, frames*outputBytesPerFrame)
	b.SetBytes(int64(len(buf)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := r.Read(buf); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*frames), "ns/frame")
}
