package player

// ddsonic (#330, Golden Ears F5): FFmpeg's decoded-audio transport. f32le is
// the default when nothing chose a depth; an explicit 16 keeps s16le.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gopxl/beep/v2"
)

func TestQualityFFmpegBitDepth(t *testing.T) {
	tests := []struct {
		name string
		in   int
		want int
	}{
		{"unset takes the f32le default", 0, 32},
		{"explicit 32", 32, 32},
		{"explicit 16", 16, 16},
		{"any other depth keeps the s16le fallback", 24, 16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Quality{BitDepth: tt.in}).ffmpegBitDepth(); got != tt.want {
				t.Errorf("Quality{BitDepth: %d}.ffmpegBitDepth() = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

// transportFFmpeg is a fake ffmpeg that records its arguments and answers in
// the PCM format they ask for. Each answer is two stereo frames and then half
// a frame, which a reader must drop:
//
//	f32le: (1.25, -2^-20), (2^-20, -1.25), then 4 bytes of 1.0
//	s16le: (32767, 0), (0, -32768), then 2 bytes
//
// 1.25 and 2^-20 are exact in float32. Above full scale and below 16-bit
// resolution, they are the two values the s16le transport cannot carry (#330,
// Golden Ears F5). It never reads its input or opens a URL.
const transportFFmpeg = `#!/bin/sh
printf '%s\n' "$*" >> "$FFMPEG_ARGS"
case " $* " in
*" -f f32le -acodec pcm_f32le "*)
  printf '\000\000\240\077\000\000\200\265\000\000\200\065\000\000\240\277\000\000\200\077' ;;
*" -f s16le -acodec pcm_s16le "*)
  printf '\377\177\000\000\000\000\000\200\000' ;;
*) printf 'unexpected PCM arguments\n' >&2; exit 3 ;;
esac
`

// installTransportFFmpeg puts transportFFmpeg, and an ffprobe reporting ten
// seconds, first on PATH, and returns the file its arguments go to.
func installTransportFFmpeg(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell fixtures")
	}
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "ffmpeg-args")
	writeExecutable(t, filepath.Join(dir, "ffmpeg"), transportFFmpeg)
	writeExecutable(t, filepath.Join(dir, "ffprobe"), "#!/bin/sh\nprintf '10\\n'\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FFMPEG_ARGS", argsPath)
	return argsPath
}

// transportFrames is what each transport delivers of transportFFmpeg's answer.
var transportFrames = map[int][][2]float64{
	32: {{1.25, -1.0 / (1 << 20)}, {1.0 / (1 << 20), -1.25}},
	16: {{32767.0 / 32768, 0}, {0, -1}},
}

var transportArgs = map[int]string{
	32: "-f f32le -acodec pcm_f32le",
	16: "-f s16le -acodec pcm_s16le",
}

// streamTransportFrames reads decoder to its end in one-frame blocks, as the
// speaker's smallest pull, and checks what it delivered and where it stopped.
func streamTransportFrames(t *testing.T, decoder beep.StreamSeekCloser, depth, startPos int) {
	t.Helper()
	want := transportFrames[depth]
	sample := make([][2]float64, 1)
	for i, w := range want {
		n, ok := decoder.Stream(sample)
		if n != 1 || !ok {
			t.Fatalf("frame %d: Stream() = (%d, %v), want (1, true)", i, n, ok)
		}
		if sample[0] != w {
			t.Errorf("frame %d = %v, want %v", i, sample[0], w)
		}
	}
	if n, ok := decoder.Stream(sample); n != 0 || ok {
		t.Errorf("Stream() after the complete frames = (%d, %v), want (0, false): a half frame was delivered", n, ok)
	}
	if got := decoder.Position(); got != startPos+len(want) {
		t.Errorf("Position() = %d, want %d", got, startPos+len(want))
	}
}

func assertTransportArgs(t *testing.T, argsPath string, depth, invocations int) []string {
	t.Helper()
	data, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != invocations {
		t.Fatalf("FFmpeg invocations = %d, want %d: %q", len(lines), invocations, data)
	}
	for _, line := range lines {
		if !strings.Contains(line, transportArgs[depth]+" -ar 100 -ac 2 ") {
			t.Errorf("FFmpeg args %q do not ask for %s at 100 Hz stereo", line, transportArgs[depth])
		}
	}
	return lines
}

func checkTransportFormat(t *testing.T, format beep.Format, depth int) {
	t.Helper()
	want := beep.Format{SampleRate: 100, NumChannels: 2, Precision: depth / 8}
	if format != want {
		t.Errorf("format = %+v, want %+v", format, want)
	}
}

// Each FFmpeg route carries the depth it was given, through its first start
// and, where it can seek, its restart.
func TestFFmpegRoutesCarryTheTransport(t *testing.T) {
	for _, depth := range []int{32, 16} {
		t.Run(fmt.Sprintf("%d/local file with seek restart", depth), func(t *testing.T) {
			argsPath := installTransportFFmpeg(t)
			decoder, format, err := decodeFFmpegLocal(filepath.Join(t.TempDir(), "track.m4a"), 100, depth)
			if err != nil {
				t.Fatalf("decodeFFmpegLocal() error = %v", err)
			}
			defer decoder.Close()
			checkTransportFormat(t, format, depth)
			if decoder.Len() != 1000 {
				t.Errorf("Len() = %d, want 1000", decoder.Len())
			}
			streamTransportFrames(t, decoder, depth, 0)
			if err := decoder.Seek(500); err != nil {
				t.Fatalf("Seek(500) error = %v", err)
			}
			streamTransportFrames(t, decoder, depth, 500)
			if err := decoder.Err(); err != nil {
				t.Errorf("Err() = %v", err)
			}
			lines := assertTransportArgs(t, argsPath, depth, 2)
			if !strings.HasPrefix(lines[1], "-ss 5.000 -i ") {
				t.Errorf("restart args = %q, want -ss 5.000 before the input", lines[1])
			}
		})

		t.Run(fmt.Sprintf("%d/direct URL", depth), func(t *testing.T) {
			argsPath := installTransportFFmpeg(t)
			p := &Player{sr: 100, bitDepth: depth}
			decoder, format, err := p.decodeFFmpegURLStream("https://media.example.invalid/live.m3u8")
			if err != nil {
				t.Fatalf("decodeFFmpegURLStream() error = %v", err)
			}
			defer decoder.Close()
			checkTransportFormat(t, format, depth)
			streamTransportFrames(t, decoder, depth, 0)
			if err := decoder.Err(); err != nil {
				t.Errorf("Err() = %v", err)
			}
			assertTransportArgs(t, argsPath, depth, 1)
		})

		t.Run(fmt.Sprintf("%d/live stdin", depth), func(t *testing.T) {
			argsPath := installTransportFFmpeg(t)
			decoder, format, err := decodeFFmpegPipeStream(io.NopCloser(strings.NewReader("synthetic body")), 100, depth, true)
			if err != nil {
				t.Fatalf("decodeFFmpegPipeStream() error = %v", err)
			}
			defer decoder.Close()
			if err := decoder.waitForInitialAudio(ffmpegPipeTimeout); err != nil {
				t.Fatalf("waitForInitialAudio() error = %v", err)
			}
			checkTransportFormat(t, format, depth)
			streamTransportFrames(t, decoder, depth, 0)
			if err := decoder.Err(); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("Err() = %v, want a live stream's unexpected EOF", err)
			}
			lines := assertTransportArgs(t, argsPath, depth, 1)
			if !strings.HasPrefix(lines[0], "-i pipe:0 ") {
				t.Errorf("args = %q, want the stdin input", lines[0])
			}
		})

		t.Run(fmt.Sprintf("%d/finite nav buffer with seek restart", depth), func(t *testing.T) {
			argsPath := installTransportFFmpeg(t)
			nb := newCompletedTestNavBuffer(t, []byte("HEADpayload"))
			decoder, format, err := decodeNavFFmpeg(nb, 100, depth, 1000)
			if err != nil {
				t.Fatalf("decodeNavFFmpeg() error = %v", err)
			}
			defer decoder.Close()
			checkTransportFormat(t, format, depth)
			streamTransportFrames(t, decoder, depth, 0)
			if err := decoder.Seek(250); err != nil {
				t.Fatalf("Seek(250) error = %v", err)
			}
			streamTransportFrames(t, decoder, depth, 250)
			lines := assertTransportArgs(t, argsPath, depth, 2)
			if !strings.HasPrefix(lines[1], "-i pipe:0 -ss 2.500 ") {
				t.Errorf("restart args = %q, want -ss 2.500 after the stdin input", lines[1])
			}
		})
	}
}

// A player given no depth, as player.New makes from Quality{}, builds a local
// FFmpeg pipeline on the f32le transport.
func TestUnsetQualityBuildsFloatFFmpegPipeline(t *testing.T) {
	argsPath := installTransportFFmpeg(t)
	path := filepath.Join(t.TempDir(), "track.m4a")
	if err := os.WriteFile(path, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &Player{sr: 100, bitDepth: Quality{}.ffmpegBitDepth()}
	tp, err := p.buildPipeline(path)
	if err != nil {
		t.Fatalf("buildPipeline() error = %v", err)
	}
	defer tp.close()
	decoder, ok := tp.decoder.(*localFFmpegStreamer)
	if !ok {
		t.Fatalf("decoder = %T, want *localFFmpegStreamer", tp.decoder)
	}
	checkTransportFormat(t, tp.format, 32)
	streamTransportFrames(t, decoder, 32, 0)
	assertTransportArgs(t, argsPath, 32, 1)
}
