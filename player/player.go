package player

import (
	"context"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
)

// Quality holds configurable audio output parameters.
type Quality struct {
	SampleRate      int // output sample rate in Hz (e.g. 44100, 48000)
	BufferMs        int // speaker buffer in milliseconds
	ResampleQuality int // beep resample quality factor (1–4)
	BitDepth        int // FFmpeg decoded-audio transport; see ffmpegBitDepth
}

// ffmpegBitDepth is the transport FFmpeg hands decoded audio over in: 32 is
// float PCM (f32le), 16 is signed 16-bit PCM (s16le). It is no file's or
// device's bit depth. Zero, a Quality that chose no depth, takes the f32le
// default config.toml has when bit_depth is absent (ddsonic, #330); any other
// value but 32 keeps the s16le it always selected. config clamps bit_depth to
// 16 or 32 before the player sees it.
func (q Quality) ffmpegBitDepth() int {
	switch q.BitDepth {
	case 0, 32:
		return 32
	default:
		return 16
	}
}

// StreamerFactory creates a beep.StreamSeekCloser for a custom URI scheme
// (e.g., spotify:track:xxx). Returns the streamer, its format, the track
// duration, and any error.
type StreamerFactory func(uri string) (beep.StreamSeekCloser, beep.Format, time.Duration, error)

// Player is the audio engine managing the playback pipeline:
//
//	[Gapless] -> [10x Biquad EQ] -> [Volume] -> [Tap] -> [Ctrl] -> speaker
//	     ↑
//	     ├─ current: [Decode A] → [Resample A]
//	     └─ next:    [Decode B] → [Resample B]  (preloaded)
type Player struct {
	mu              sync.Mutex
	lifecycleMu     sync.Mutex // serializes source commits without covering setup or process waits
	loads           trackLoads // ddsonic: tracks still loading, guarded by lifecycleMu (loading_factory_ddsonic.go)
	sr              beep.SampleRate
	gapless         *gaplessStreamer
	current         *trackPipeline // active track's resources
	nextPipeline    *trackPipeline // preloaded track's resources
	started         bool           // true after first speaker.Play()
	suspendMu       sync.Mutex     // guards suspended, dropQueued and speaker suspend/resume/drop calls
	suspended       bool           // true when speaker.Suspend() has been called
	dropQueued      bool           // the suspended speaker holds samples of a stopped track (ddsonic: or from before a paused seek); resumeSpeaker drops them
	drainGen        atomic.Uint64  // ddsonic: invalidates a pending suspendAfterDrain (#83)
	ctrl            *beep.Ctrl
	volume          atomic.Uint64     // dB stored as Float64bits, range [MinVolume, MaxVolume]
	muted           atomic.Bool       // ddsonic: silence in the volume stage, apart from volume (#274)
	normalization   atomic.Int32      // ddsonic: Volume Normalization's mode, taken as a local track starts (replaygain_ddsonic.go)
	speed           atomic.Uint64     // playback speed ratio as Float64bits; 1.0 = normal
	speeder         *speedStreamer    // ddsonic: the chain's speed stage, reset on a switch, seek or Stop (#214); nil until started
	eqBands         [10]atomic.Uint64 // dB stored as math.Float64bits
	tap             *tap
	playing         atomic.Bool
	paused          atomic.Bool
	mono            atomic.Bool
	fade            fadeGain // ddsonic: the sleep timer's fade-out (fade_ddsonic.go)
	resampleQuality int
	bitDepth        int // 16 or 32
	tapBufferFrames int
	// speakerBufferFrames is the audio backend's buffer, in frames: the latency
	// between a frame reaching the tap and the same frame being heard.
	speakerBufferFrames int

	gaplessAdvance atomic.Bool   // set when gapless transition fires
	playGen        atomic.Uint64 // current UI playback request; rejects stale asynchronous starts
	preloadGen     atomic.Uint64 // current preload request; rejects stale background preloads

	lastPlayedDuration time.Duration // real duration of the track finished by the last gapless swap

	streamTitle      atomic.Value               // stores StreamTitleEvidence: the shown slot's (stream_title_ddsonic.go)
	customFactories  map[string]StreamerFactory // URI scheme prefix -> factory (e.g. "spotify:" -> fn)
	bufferedURLMatch func(string) bool          // optional: returns true for URLs needing navBuffer pipeline
	sourceResolvers  map[string]SourceResolver  // URI scheme prefix -> play-time source resolver (e.g. "tidal://")

	// ddsonic: as customFactories, for sources that load first (loading_factory_ddsonic.go)
	loadingFactories map[string]LoadingStreamerFactory

	streamMetaResolver StreamMetadataResolver // optional: API-based now-playing for streams without ICY
	metaCancel         context.CancelFunc     // cancels the active metadata poller; guarded by mu (ddsonic: p.current's, stream_metadata_ddsonic.go)

	// ddsonic: the title slot StreamTitle shows (stream_title_ddsonic.go)
	titleMu    sync.Mutex
	titleShown *streamTitleSlot
}

// StreamMetadataResolver matches a stream URL to a now-playing fetcher for
// broadcasters that carry no inline ICY metadata (e.g. NTS, FIP) and instead
// publish the current track via a separate JSON API. It returns a fetch
// function, the poll interval, and ok=false when the URL is not recognized.
type StreamMetadataResolver func(streamURL string) (fetch func(ctx context.Context) (string, error), interval time.Duration, ok bool)

// maxAnalysisWindow is the largest window the visualizer asks for in one read
// (the classic peak meter's 4096-sample FFT). The package cannot import ui, so
// the value is duplicated here; it only needs to be an upper bound.
const maxAnalysisWindow = 4096

// tapRingFrames sizes the tap's ring buffer. The waveform read position sits
// speakerFrames behind the newest frame — that is where audio is actually
// audible — so the ring has to hold that lag *plus* a full analysis window on
// top of it. Sized to the backend buffer alone, the oldest end of the window
// would read frames that have already been overwritten.
func tapRingFrames(speakerFrames int) int {
	return max(4096, speakerFrames+maxAnalysisWindow)
}

// New creates a Player and initializes the speaker with the given quality settings.
func New(q Quality) (*Player, error) {
	if q.SampleRate <= 0 || q.BufferMs <= 0 || q.ResampleQuality <= 0 {
		return nil, fmt.Errorf("invalid quality settings: SampleRate=%d, BufferMs=%d, ResampleQuality=%d",
			q.SampleRate, q.BufferMs, q.ResampleQuality)
	}
	sr := beep.SampleRate(q.SampleRate)
	if err := speaker.Init(sr, sr.N(time.Duration(q.BufferMs)*time.Millisecond)); err != nil {
		return nil, fmt.Errorf("speaker init: %w", err)
	}
	bitDepth := q.ffmpegBitDepth()
	p := &Player{
		sr:                  sr,
		resampleQuality:     q.ResampleQuality,
		bitDepth:            bitDepth,
		tapBufferFrames:     tapRingFrames(sr.N(time.Duration(q.BufferMs) * time.Millisecond)),
		speakerBufferFrames: sr.N(time.Duration(q.BufferMs) * time.Millisecond),
	}
	p.speed.Store(math.Float64bits(1.0))
	p.gapless = &gaplessStreamer{}
	// Suspend the speaker immediately; the ALSA audio callback goroutine
	// burns ~2% CPU even on silence. Resume is called on every Play().
	//
	// Suspend is also where a failed device open first becomes visible: oto
	// opens the device on a background goroutine and only stores the error,
	// so speaker.Init above returns nil even when every candidate device
	// failed. Without this check playback silently no-ops while the UI and
	// `cliamp status` keep reporting "playing".
	if err := speaker.Suspend(); err != nil {
		return nil, fmt.Errorf("audio output unavailable: %w%s", err, audioOutputHint())
	}
	p.suspended = true
	p.gapless.onSwap = func(token uint64) {
		// Called from audio thread (goroutine) when gapless transition occurs.
		// Swap current ← nextPipeline and close the old one. The API metadata
		// poller is intentionally not restarted here: gapless advance is for
		// finite tracks, while resolver-backed streams (NTS, FIP) are infinite
		// live radio that is never preloaded as a gapless next track.
		// ddsonic: the replaced pipeline's poller stops with it.
		p.handleGaplessSwap(token)
	}
	return p, nil
}

func (p *Player) handleGaplessSwap(token uint64) {
	p.mu.Lock()
	next := p.nextPipeline
	if next == nil || next.gaplessToken != token {
		p.mu.Unlock()
		return
	}
	old := p.current
	p.current = next
	p.nextPipeline = nil
	if old != nil {
		// Stash the finished track's real duration before closing its
		// pipeline: once the swap lands, p.current reports the next track.
		if n := old.decoder.Len(); n > 0 && old.format.SampleRate != 0 {
			p.lastPlayedDuration = old.format.SampleRate.D(n)
		} else {
			p.lastPlayedDuration = old.knownDuration
		}
	}
	p.commitStreamTitleLocked(next.title, 0) // ddsonic: with p.current; no generation names it yet
	p.replaceStreamMetadataLocked(nil, nil)  // ddsonic: stream_metadata_ddsonic.go
	p.mu.Unlock()
	if old != nil {
		go old.close()
	}
	p.gaplessAdvance.Store(true)
}

// LastPlayedDuration returns the real duration of the track finished by the
// most recent gapless transition. Meaningful right after GaplessAdvanced
// reports true; callers use it when playlist metadata lacks a duration.
func (p *Player) LastPlayedDuration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastPlayedDuration
}

// Play opens and starts playing an audio file. On the first call it builds
// the long-lived EQ → volume → tap → ctrl chain and starts the speaker.
// Subsequent calls swap only the track source via the gapless streamer.
// knownDuration is the metadata duration (use 0 if unknown); it is used as a
// fallback when the decoder cannot determine the length (e.g. HTTP streams).
func (p *Player) Play(path string, knownDuration time.Duration) error {
	return p.PlayAt(path, knownDuration, 0)
}

// PlayAt is Play, starting at offset. The decoder is positioned before the
// pipeline reaches the speaker, so no audio plays from 0:00.
func (p *Player) PlayAt(path string, knownDuration, offset time.Duration) error {
	return p.playAt(path, knownDuration, offset, 0, false)
}

// SetPlaybackGeneration invalidates asynchronous playback starts from older
// UI requests. It waits for an in-progress source commit to finish so a new
// generation cannot race its final ownership check.
func (p *Player) SetPlaybackGeneration(generation uint64) {
	p.lifecycleMu.Lock()
	p.playGen.Store(generation)
	p.declarePlaybackLocked() // ddsonic: the request before this one is no longer wanted
	p.lifecycleMu.Unlock()
}

// PlayAtForGeneration starts a stream only when generation is still current.
func (p *Player) PlayAtForGeneration(path string, knownDuration, offset time.Duration, generation uint64) error {
	return p.playAt(path, knownDuration, offset, generation, true)
}

func (p *Player) playAt(path string, knownDuration, offset time.Duration, generation uint64, requireCurrent bool) error {
	// ddsonic: no title while the start connects; the playing pipeline's
	// again if it installs nothing (stream_title_ddsonic.go).
	pending := p.newStreamTitleSlot()
	p.showStreamTitle(pending)
	defer p.releaseStreamTitle(pending)
	tp, load, err := p.buildPlayPipeline(path, generation, requireCurrent) // ddsonic: loading_factory_ddsonic.go
	defer p.endLoad(load)
	if err != nil {
		return fmt.Errorf("play at %v: %w", offset, err)
	}
	if tp == nil {
		return nil // its load was discarded; the caller's generation check drops this request
	}
	tp.setKnownDuration(knownDuration)
	if offset > 0 && tp.seekable {
		if sample := relativeSeekSample(tp, offset); sample > 0 {
			// Ignored deliberately: a failed seek should start the track from
			// the beginning, not refuse to play it.
			_ = tp.decoder.Seek(sample)
		}
	}
	if requireCurrent {
		return p.playPipelineForGeneration(tp, generation)
	}
	return p.playPipeline(tp)
}

// playPipeline wires a ready-to-play trackPipeline into the speaker chain.
// On the first call it builds the long-lived EQ → volume → tap → ctrl chain.
// Subsequent calls swap only the track source via the gapless streamer.
func (p *Player) playPipeline(tp *trackPipeline) error {
	return p.playPipelineForGeneration(tp, 0)
}

func (p *Player) playPipelineForGeneration(tp *trackPipeline, generation uint64) error {
	p.lifecycleMu.Lock()
	if generation != 0 && p.playGen.Load() != generation {
		p.lifecycleMu.Unlock()
		go tp.close()
		return nil
	}
	if !p.claimLoadLocked(tp) { // ddsonic: its load was discarded (loading_factory_ddsonic.go)
		p.lifecycleMu.Unlock()
		go tp.close()
		return nil
	}
	// The suspended speaker still holds the samples of a paused track. Only
	// a plain resume of that track may play them.
	paused := p.paused.Load() // ddsonic: read once (#83)
	if paused {
		// ddsonic: the chain still holds the paused track (togglePause),
		// and the device may read it between the resume and the swap
		// below, which unpauses (#83).
		speaker.Lock()
		if p.ctrl != nil {
			p.ctrl.Paused = true
		}
		speaker.Unlock()
	}
	p.resumeSpeaker(paused)

	// ddsonic: installed under the generation just checked, or for a start
	// that names none, the one current (stream_title_ddsonic.go).
	installedGen := generation
	if installedGen == 0 {
		installedGen = p.playGen.Load()
	}
	// ddsonic: API-based now-playing for streams without ICY metadata, polled
	// from the install that makes tp p.current (stream_metadata_ddsonic.go).
	// Resolved here, not in buildPipeline, so preloaded pipelines that may
	// never play don't spawn pollers.
	feed := p.resolveStreamMetadata(tp.path)

	// Collect old pipelines to close after releasing locks.
	var oldCurrent, oldNext *trackPipeline

	p.mu.Lock()
	started := p.started
	active := p.current
	p.mu.Unlock()

	if started {
		// A nav/pipe decoder may be blocked in Stream while the speaker mutex is
		// held. Interrupt it first so source replacement can acquire the mutex.
		if active != nil {
			p.gapless.SetNext(nil)
			active.interrupt()
		}
		// Lock the speaker so the goroutine finishes any in-progress Stream()
		// call before we swap the source and unpause. The ctrl.Paused write
		// must happen under the speaker lock because the audio thread reads it
		// on every Stream() call.
		speaker.Lock()
		p.gapless.Replace(tp.stream)
		p.speeder.reset() // ddsonic (#214)
		p.gaplessAdvance.Store(false)
		p.ctrl.Paused = false
		p.mu.Lock()
		oldCurrent = p.current
		oldNext = p.nextPipeline
		p.current = tp
		p.nextPipeline = nil
		p.commitStreamTitleLocked(tp.title, installedGen) // ddsonic: with p.current
		p.replaceStreamMetadataLocked(feed, tp.title)     // ddsonic: with p.current
		p.playing.Store(true)
		p.paused.Store(false)
		p.mu.Unlock()
		speaker.Unlock()
	} else {
		p.mu.Lock()
		p.gapless.Replace(tp.stream)
		p.gaplessAdvance.Store(false)

		// Build the long-lived pipeline once
		var s beep.Streamer = p.gapless
		p.speeder = newSpeedStreamer(s, &p.speed)
		s = p.speeder

		for i := range 10 {
			s = newBiquad(s, eqFreqs[i], 1.4, &p.eqBands[i], float64(p.sr))
		}

		p.tap = newTap(s, p.tapBufferFrames, int(p.sr), p.speakerBufferFrames)
		s = &volumeStreamer{s: p.tap, vol: &p.volume, mono: &p.mono, muted: &p.muted, cachedDB: math.NaN(), fade: &p.fade} // ddsonic: fade, mute
		p.ctrl = &beep.Ctrl{Streamer: s}
		p.started = true
		p.current = tp
		p.nextPipeline = nil
		p.commitStreamTitleLocked(tp.title, installedGen) // ddsonic: with p.current
		p.replaceStreamMetadataLocked(feed, tp.title)     // ddsonic: with p.current
		p.playing.Store(true)
		p.paused.Store(false)
		p.mu.Unlock()
	}

	if !started {
		speaker.Play(p.ctrl)
	}
	p.lifecycleMu.Unlock()
	if testHookAfterInstall != nil {
		testHookAfterInstall(tp) // ddsonic: stream_title_ddsonic.go
	}
	// Close old resources asynchronously to avoid blocking the caller
	// (UI thread) on slow Close() operations (ffmpeg wait, HTTP teardown).
	go closePipelines(oldCurrent, oldNext)
	return nil
}

// Preload builds a pipeline for the next track and queues it for gapless transition.
// knownDuration is the metadata duration (use 0 if unknown).
func (p *Player) Preload(path string, knownDuration time.Duration) error {
	tp, err := p.buildPreloadPipeline(path) // ddsonic: loading_factory_ddsonic.go
	if err != nil {
		return err
	}
	tp.setKnownDuration(knownDuration)
	return p.preloadPipeline(tp)
}

// BeginPreload invalidates older preload work and returns the current token.
func (p *Player) BeginPreload() uint64 {
	gen := p.preloadGen.Add(1)
	return gen
}

// PreloadForGeneration queues a stream only when generation is still current.
func (p *Player) PreloadForGeneration(path string, knownDuration time.Duration, generation uint64) error {
	tp, err := p.buildPreloadPipeline(path) // ddsonic: loading_factory_ddsonic.go
	if err != nil {
		return err
	}
	tp.setKnownDuration(knownDuration)
	return p.preloadPipelineForGeneration(tp, generation)
}

// preloadPipeline queues a ready trackPipeline for gapless transition.
func (p *Player) preloadPipeline(tp *trackPipeline) error {
	return p.preloadPipelineForGeneration(tp, 0)
}

func (p *Player) preloadPipelineForGeneration(tp *trackPipeline, generation uint64) error {
	// Lock speaker to atomically swap the gapless next stream, ensuring no
	// in-flight transition reads from the old pipeline we're about to close.
	speaker.Lock()
	p.mu.Lock()
	if generation != 0 && p.preloadGen.Load() != generation {
		p.mu.Unlock()
		speaker.Unlock()
		go tp.close()
		return nil
	}
	old := p.nextPipeline
	p.nextPipeline = tp
	// Keep Player's pipeline state and gapless' token registration atomic with
	// respect to the asynchronous transition callback.
	tp.gaplessToken = p.gapless.SetNext(tp.stream)
	p.mu.Unlock()
	speaker.Unlock()

	if old != nil {
		old.close()
	}
	return nil
}

// ClearPreload discards the preloaded next track (e.g., when shuffle/repeat changes).
// Speaker is locked to ensure no in-flight gapless transition can reference the
// pipeline we're about to close.
func (p *Player) ClearPreload() {
	p.preloadGen.Add(1)
	speaker.Lock()
	p.gapless.SetNext(nil)
	speaker.Unlock()

	p.mu.Lock()
	old := p.nextPipeline
	p.nextPipeline = nil
	p.mu.Unlock()

	if old != nil {
		old.close()
	}
}

// GaplessAdvanced returns true (once) when a gapless transition happened.
func (p *Player) GaplessAdvanced() bool {
	return p.gaplessAdvance.CompareAndSwap(true, false)
}

// TogglePause toggles between paused and playing states.
// When pausing, the speaker is suspended to save CPU; when unpausing
// it is resumed so the audio callback drains the queued samples.
func (p *Player) TogglePause() {
	p.togglePause() // ddsonic: no silence left in the device (#83, output_ddsonic.go)
}

// Stop halts playback and releases resources. The speaker is suspended so
// the ALSA audio callback goroutine blocks (zero CPU) instead of streaming
// silence. Resume is called automatically on the next Play().
func (p *Player) Stop() {
	// Reject a preload still loading in the background, as ClearPreload does,
	// so it cannot arm a next track on the stopped player.
	p.preloadGen.Add(1)
	p.lifecycleMu.Lock()
	// ddsonic: a track still loading has no pipeline to stop yet. Discarded
	// under lifecycleMu, a load is either installed before this and stopped
	// below, or refused when it is ready (loading_factory_ddsonic.go).
	p.stopLoadsLocked()
	p.mu.Lock()
	active := p.current
	p.mu.Unlock()
	if active != nil {
		p.gapless.SetNext(nil)
		active.interrupt()
	}

	// Lock speaker to ensure the goroutine finishes any in-progress Stream()
	// call, then clear the source and pause. After unlock, the speaker will
	// only see silence from the gapless streamer (paused ctrl).
	speaker.Lock()
	p.gapless.Clear()
	p.speeder.reset() // ddsonic (#214)
	p.gaplessAdvance.Store(false)
	if p.ctrl != nil {
		p.ctrl.Paused = true
	}
	p.mu.Lock()
	oldCurrent := p.current
	oldNext := p.nextPipeline
	p.current = nil
	p.nextPipeline = nil
	p.replaceStreamMetadataLocked(nil, nil) // ddsonic: with p.current (stream_metadata_ddsonic.go)
	p.playing.Store(false)
	p.paused.Store(false)
	p.mu.Unlock()
	speaker.Unlock()
	// ddsonic: not with the track's last frames in the device; under
	// lifecycleMu, so a start cannot resume before a paused stop is marked (#83)
	p.suspendAfterDrain()
	p.lifecycleMu.Unlock()

	// Now safe to close decoder resources: speaker cannot be reading them.

	closePipelines(oldCurrent, oldNext)
}

// Seek moves the playback position by the given duration (positive or negative).
// For seekable local files, the decoder's Seek method is used directly.
// Returns nil immediately for non-seekable streams (e.g., Icecast radio).
// FFmpeg replacements are prepared before the speaker lock is acquired. The
// lock only covers decoder commit and preload invalidation.
// Clears the preloaded next pipeline to prevent a stale gapless transition.
func (p *Player) Seek(d time.Duration) error {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return nil
	}

	if seeker, ok := cur.decoder.(preparedFFmpegSeeker); ok {
		newSample := relativeSeekSample(cur, d)
		prepared, err := seeker.prepareSeek(newSample)
		if err != nil {
			return err
		}
		return p.commitPreparedSeek(cur, seeker, prepared)
	}

	// Other local decoders use their native Seek implementation.
	if !cur.seekable {
		return nil
	}

	p.lifecycleMu.Lock()
	speaker.Lock()
	p.mu.Lock()
	if p.current != cur {
		p.mu.Unlock()
		speaker.Unlock()
		p.lifecycleMu.Unlock()
		return nil
	}
	p.mu.Unlock()
	newSample := relativeSeekSample(cur, d)
	if err := cur.decoder.Seek(newSample); err != nil {
		speaker.Unlock()
		p.lifecycleMu.Unlock()
		return err
	}
	p.speeder.reset() // ddsonic (#214)
	// Invalidate the preloaded next pipeline — the gapless transition point
	// has moved and the old preload may be stale. The speaker lock is already
	// held, so we can safely clear the gapless next stream.
	p.gapless.SetNext(nil)
	p.mu.Lock()
	old := p.nextPipeline
	p.nextPipeline = nil
	p.mu.Unlock()
	speaker.Unlock()
	p.markQueuedStale() // ddsonic: a seek while paused (#83)
	p.lifecycleMu.Unlock()
	if old != nil {
		old.close()
	}
	return nil
}

type preparedFFmpegSeeker interface {
	prepareSeek(int) (*preparedFFmpegSeek, error)
	seekMatches(*preparedFFmpegSeek) bool
	commitPreparedSeek(*preparedFFmpegSeek) (ffmpegPipe, bool)
	interrupt()
}

func relativeSeekSample(cur *trackPipeline, d time.Duration) int {
	curDur := cur.format.SampleRate.D(cur.decoder.Position())
	newSample := max(cur.format.SampleRate.N(curDur+d), 0)
	if length := cur.decoder.Len(); length > 0 && newSample >= length {
		return length - 1
	}
	return newSample
}

func (p *Player) commitPreparedSeek(cur *trackPipeline, seeker preparedFFmpegSeeker, prepared *preparedFFmpegSeek) error {
	p.lifecycleMu.Lock()
	p.mu.Lock()
	current := p.current == cur
	p.mu.Unlock()
	if !current || !seeker.seekMatches(prepared) {
		p.lifecycleMu.Unlock()
		_ = prepared.close()
		return nil
	}

	// Prevent interruption-driven EOF from advancing to a stale preload while
	// the speaker finishes its active Stream call.
	p.gapless.SetNext(nil)
	seeker.interrupt()

	speaker.Lock()
	p.mu.Lock()
	current = p.current == cur && seeker.seekMatches(prepared)
	if !current {
		p.mu.Unlock()
		speaker.Unlock()
		p.lifecycleMu.Unlock()
		_ = prepared.close()
		return nil
	}

	oldPipe, _ := seeker.commitPreparedSeek(prepared)
	oldNext := p.nextPipeline
	p.nextPipeline = nil
	p.mu.Unlock()
	p.gapless.Replace(cur.stream)
	p.speeder.reset() // ddsonic (#214)
	p.gaplessAdvance.Store(false)
	speaker.Unlock()
	p.markQueuedStale() // ddsonic: a seek while paused (#83)
	p.lifecycleMu.Unlock()

	_ = oldPipe.stop()
	closePipelines(oldNext)
	return nil
}

// IsStreamSeek reports whether seeking requires a slow HTTP reconnect.
func (p *Player) IsStreamSeek() bool {
	return false
}

// Position returns the current playback position.
func (p *Player) Position() time.Duration {
	speaker.Lock()
	defer speaker.Unlock()
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0
	}
	if cur.livePrefetch != nil {
		return cur.livePrefetch.Position()
	}
	return cur.format.SampleRate.D(cur.decoder.Position())
}

// Duration returns the total duration of the current track.
// For seekable local files it is derived from the decoder's sample count.
// For HTTP streams where the decoder reports Len()==0, the metadata hint
// stored at pipeline build time (knownDuration) is returned instead.
func (p *Player) Duration() time.Duration {
	speaker.Lock()
	defer speaker.Unlock()
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0
	}
	if cur.livePrefetch != nil {
		if cur.knownDuration > 0 {
			return cur.knownDuration
		}
		return cur.decodedDuration
	}
	if n := cur.decoder.Len(); n > 0 {
		return cur.format.SampleRate.D(n)
	}
	return cur.knownDuration
}

// PositionAndDuration returns both position and duration under a single
// speaker lock, avoiding two separate lock acquisitions per tick.
func (p *Player) PositionAndDuration() (time.Duration, time.Duration) {
	speaker.Lock()
	defer speaker.Unlock()
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0, 0
	}
	if cur.livePrefetch != nil {
		dur := cur.knownDuration
		if dur <= 0 {
			dur = cur.decodedDuration
		}
		return cur.livePrefetch.Position(), dur
	}
	pos := cur.format.SampleRate.D(cur.decoder.Position())
	var dur time.Duration
	if n := cur.decoder.Len(); n > 0 {
		dur = cur.format.SampleRate.D(n)
	} else {
		dur = cur.knownDuration
	}
	return pos, dur
}

// MinVolume and MaxVolume are the fixed adjustable range in dB. ddsonic
// (#274 §12): the configurable floor (volume_min) is retired, and the command
// line refuses values outside the range rather than relying on this clamp.
// Silence is mute (SetMuted), not a step below the floor.
const (
	MinVolume = -50.0
	MaxVolume = 6.0
)

// SetVolume sets the volume in dB, clamped to [MinVolume, MaxVolume]. It
// leaves mute as it is: unmuting is the caller's, for the user's commands.
func (p *Player) SetVolume(db float64) {
	p.volume.Store(math.Float64bits(max(min(db, MaxVolume), MinVolume)))
}

// SetMuted silences the output in the shared volume stage, or restores it.
// The volume stays the level set before the mute, so unmuting restores it.
func (p *Player) SetMuted(on bool) { p.muted.Store(on) }

// Muted reports whether the output is muted.
func (p *Player) Muted() bool { return p.muted.Load() }

// Volume returns the current volume in dB.
func (p *Player) Volume() float64 {
	return math.Float64frombits(p.volume.Load())
}

// SetSpeed sets the playback speed ratio, clamped to [0.25, 2.0].
// 1.0 is normal speed, 2.0 is double speed, etc.
func (p *Player) SetSpeed(ratio float64) {
	p.speed.Store(math.Float64bits(max(min(ratio, 2.0), 0.25)))
}

// Speed returns the current playback speed ratio.
func (p *Player) Speed() float64 {
	return math.Float64frombits(p.speed.Load())
}

// ToggleMono switches between stereo and mono (L+R downmix) output.
func (p *Player) ToggleMono() {
	p.mono.Store(!p.mono.Load())
}

// Mono returns true if mono output is enabled.
func (p *Player) Mono() bool {
	return p.mono.Load()
}

// SetEQBand sets a single EQ band's gain in dB, clamped to [-12, +12].
func (p *Player) SetEQBand(band int, dB float64) {
	if band < 0 || band >= 10 {
		return
	}
	p.eqBands[band].Store(math.Float64bits(max(min(dB, 12), -12)))
}

// EQBands returns a copy of all 10 EQ band gains.
func (p *Player) EQBands() [10]float64 {
	var bands [10]float64
	for i := range 10 {
		bands[i] = math.Float64frombits(p.eqBands[i].Load())
	}
	return bands
}

// IsPlaying returns true if a track is loaded and playing (possibly paused).
func (p *Player) IsPlaying() bool {
	return p.playing.Load()
}

// IsPaused returns true if playback is paused.
func (p *Player) IsPaused() bool {
	return p.paused.Load()
}

// IsLiveStream reports whether ICY headers identify the current response as
// live radio. A known duration takes precedence over transport metadata.
func (p *Player) IsLiveStream() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current != nil && p.current.live && p.current.knownDuration <= 0 && p.current.decodedDuration <= 0
}

// Drained returns true if the current track ended with no preloaded next track.
func (p *Player) Drained() bool {
	return p.gapless.Drained()
}

// HasPreload returns true if a next track is already queued for gapless transition.
func (p *Player) HasPreload() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nextPipeline != nil
}

// StreamTitle returns the current ICY stream title (e.g., "Artist - Song").
// Returns "" when no ICY metadata has been received from the playing stream.
func (p *Player) StreamTitle() string {
	return p.StreamTitleEvidence().Title // ddsonic: stream_title_ddsonic.go
}

// RegisterStreamMetadataResolver installs a resolver used to pull now-playing
// metadata for streams that lack inline ICY metadata. Pass nil to disable.
func (p *Player) RegisterStreamMetadataResolver(r StreamMetadataResolver) {
	p.mu.Lock()
	p.streamMetaResolver = r
	p.mu.Unlock()
}

// pollStreamMetadata fetches the current title immediately and then on each
// interval tick until ctx is cancelled, publishing non-empty titles to the
// stream's title slot. A title fetched after cancellation is discarded, and
// one fetched while the next stream connects is not shown for it.
func pollStreamMetadata(ctx context.Context, fetch func(context.Context) (string, error), interval time.Duration, title *streamTitleSlot) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		got, err := fetch(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil && got != "" {
			title.set(got)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Seekable reports whether the current track supports seeking.
// Returns true for local files and buffered FFmpeg tracks.
func (p *Player) Seekable() bool {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return false
	}
	return cur.seekable
}

// StreamErr returns the current streamer error, if any (e.g., connection drops).
func (p *Player) StreamErr() error {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return nil
	}
	if cur.livePrefetch != nil {
		return cur.livePrefetch.Err()
	}
	return cur.decoder.Err()
}

// SamplesInto copies the latest audio samples into dst, avoiding allocation.
// Returns the number of samples written.
func (p *Player) SamplesInto(dst []float64) int {
	p.mu.Lock()
	tap := p.tap
	p.mu.Unlock()
	if tap == nil {
		return 0
	}
	return tap.SamplesInto(dst)
}

// WaveformSamplesInto copies audio samples at the current position within the
// output buffer for smooth raw visualizer rendering.
func (p *Player) WaveformSamplesInto(dst []float64) int {
	p.mu.Lock()
	tap := p.tap
	p.mu.Unlock()
	if tap == nil {
		return 0
	}
	return tap.WaveformSamplesInto(dst)
}

// StereoSamplesInto copies the latest stereo audio frames into dst.
// Returns the number of frames written.
func (p *Player) StereoSamplesInto(dst [][2]float64) int {
	p.mu.Lock()
	tap := p.tap
	p.mu.Unlock()
	if tap == nil {
		return 0
	}
	return tap.StereoSamplesInto(dst)
}

// SampleRate returns the output sample rate in Hz.
func (p *Player) SampleRate() int {
	return int(p.sr)
}

// StreamBytes returns the bytes downloaded and total content length for the
// current HTTP stream. Returns (0, 0) for local files or when no counter exists.
func (p *Player) StreamBytes() (downloaded, total int64) {
	p.mu.Lock()
	cur := p.current
	p.mu.Unlock()
	if cur == nil {
		return 0, 0
	}
	if cur.bytesRead != nil {
		downloaded = cur.bytesRead.Load()
	}
	total = cur.contentLength
	return downloaded, total
}

// RegisterStreamerFactory registers a factory for a custom URI scheme prefix
// (e.g., "spotify:"). When buildPipeline encounters a path starting with this
// prefix, it calls the factory to create the decoder instead of the normal
// file/HTTP pipeline.
func (p *Player) RegisterStreamerFactory(scheme string, f StreamerFactory) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.customFactories == nil {
		p.customFactories = make(map[string]StreamerFactory)
	}
	p.customFactories[scheme] = f
}

// RegisterBufferedURLMatcher registers a function that identifies HTTP URLs
// requiring the buffered download + ffmpeg pipeline (e.g. Subsonic stream
// endpoints). This replaces hardcoded URL pattern checks.
func (p *Player) RegisterBufferedURLMatcher(match func(string) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bufferedURLMatch = match
}

// ResolvedSource is a playable source produced by a SourceResolver at play
// time: either a direct HTTP URL, or an ordered list of media segment URLs
// whose concatenated bytes form one progressive stream (e.g. unencrypted
// DASH fMP4 segments).
type ResolvedSource struct {
	URL      string
	Segments []string
}

// SourceResolver turns a custom URI (e.g. "tidal://track/123") into a
// ResolvedSource when playback starts. Resolving at play time keeps
// short-lived signed URLs fresh no matter how long a track sat in the queue.
type SourceResolver func(uri string) (ResolvedSource, error)

// RegisterSourceResolver registers a resolver for a custom URI scheme prefix.
// Unlike RegisterStreamerFactory, the provider only supplies bytes to fetch;
// decoding stays in the player's buffered ffmpeg pipeline.
func (p *Player) RegisterSourceResolver(scheme string, r SourceResolver) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sourceResolvers == nil {
		p.sourceResolvers = make(map[string]SourceResolver)
	}
	p.sourceResolvers[scheme] = r
}

// suspendSpeaker suspends the ALSA audio callback goroutine so it blocks
// on a condition variable instead of busy-looping. Safe to call multiple
// times. The speaker keeps the samples that it queued. When drop is true,
// they belong to a track that stopped, and the next resume drops them.
func (p *Player) suspendSpeaker(drop bool) {
	p.suspendMu.Lock()
	defer p.suspendMu.Unlock()

	if p.suspended {
		p.dropQueued = p.dropQueued || drop
		return
	}
	if err := speakerSuspend(); err != nil { // ddsonic: a test seam (speaker_seam_ddsonic.go)
		// Non-fatal: the ALSA driver may return an error if the context
		// has already hit a terminal error. Continue without tracking
		// the suspended state so we don't try to resume a dead context.
		return
	}
	p.suspended = true
	p.dropQueued = drop
}

// resumeSpeaker resumes the ALSA audio callback goroutine. Safe to call
// multiple times; subsequent calls are no-ops. When drop is true, or when
// Stop marked the queued samples, it drops them first. The speaker then reads
// new samples at once, so drop only while the chain sends silence: before a
// new source starts, or after Stop cleared the source.
func (p *Player) resumeSpeaker(drop bool) {
	p.suspendMu.Lock()
	defer p.suspendMu.Unlock()

	if !p.suspended {
		return
	}
	if drop || p.dropQueued {
		p.dropSilently() // ddsonic: the chain runs while paused (output_ddsonic.go)
		p.dropQueued = false
	}
	if err := speakerResume(); err != nil { // ddsonic: a test seam (speaker_seam_ddsonic.go)
		return
	}
	p.suspended = false
}

// Close fully stops the speaker and cleans up all resources.
func (p *Player) Close() {
	p.Stop()
	speaker.Clear()
}
