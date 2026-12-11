//go:build linux

package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebitengine/oto/v3"
	"github.com/gopxl/beep/v2"
)

// otoNullChildEnv marks the child process that opens oto.
const otoNullChildEnv = "DDSONIC_TEST_OTO_NULL_CHILD"

// The output opens oto v3.4.1 with float32 samples, plays, suspends,
// resumes and closes, on ALSA's null device: everything plays, nothing is
// heard (as in acceptance/harness/env.go). oto allows one context per
// process, so a child process opens it, with HOME and XDG_CONFIG_HOME in a
// temporary directory whose .asoundrc makes the null device the default.
func TestOutputOnALSANullDevice(t *testing.T) {
	if os.Getenv(otoNullChildEnv) == "1" {
		otoNullChild(t)
		return
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".asoundrc"), []byte("pcm.!default { type null }\nctl.!default { type null }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOutputOnALSANullDevice$", "-test.v", "-test.count=1")
	var env []string
	for _, kv := range os.Environ() {
		switch strings.SplitN(kv, "=", 2)[0] {
		case "HOME", "XDG_CONFIG_HOME", "ALSA_CONFIG_PATH", otoNullChildEnv:
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), otoNullChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	t.Logf("child:\n%s", out)
	if err != nil {
		t.Fatalf("child: %v", err)
	}
	if !strings.Contains(string(out), "--- PASS: TestOutputOnALSANullDevice") {
		t.Fatal("child did not pass the test")
	}
}

// countingStreamer streams one level and counts the frames read from it.
type countingStreamer struct {
	level  float64
	frames atomic.Int64
}

func (s *countingStreamer) Stream(samples [][2]float64) (int, bool) {
	for i := range samples {
		samples[i] = [2]float64{s.level, s.level}
	}
	s.frames.Add(int64(len(samples)))
	return len(samples), true
}

func (*countingStreamer) Err() error { return nil }

func otoNullChild(t *testing.T) {
	const sr = beep.SampleRate(48000)
	bufferFrames := sr.N(250 * time.Millisecond) // the default buffer_ms
	chunk := int64(bufferFrames / 2)             // oto's player buffer, frames

	o := &audioOutput{}
	start := time.Now()
	if err := o.Init(sr, bufferFrames); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Logf("Init: %v", time.Since(start))
	player, ok := o.queue.(*oto.Player)
	if !ok {
		t.Fatalf("queue is %T, want *oto.Player", o.queue)
	}
	s := &countingStreamer{level: 0x1p-20}
	o.Play(s)

	waitFrames := func(what string, over int64) int64 {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if n := s.frames.Load(); n > over {
				return n
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d frames read, want more than %d", what, s.frames.Load(), over)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	start = time.Now()
	n := waitFrames("play", 2*chunk)
	t.Logf("play: %d frames read in %v", n, time.Since(start))

	if err := o.Suspend(); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	time.Sleep(200 * time.Millisecond) // the driver's last write and the mux's refill
	settled := s.frames.Load()
	time.Sleep(300 * time.Millisecond)
	suspended := s.frames.Load() - settled
	t.Logf("suspended: %d frames read in 300ms", suspended)
	if suspended > 2*chunk {
		t.Errorf("suspended: %d frames read in 300ms, want at most %d (two player buffers)", suspended, 2*chunk)
	}

	if err := o.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	start = time.Now()
	n = waitFrames("resume", s.frames.Load()+2*chunk)
	t.Logf("resume: %d frames read, %v to read two player buffers more", n, time.Since(start))

	o.Drop() // Seek empties oto's queue; it refills from the mixer
	if err := player.Err(); err != nil {
		t.Fatalf("player error: %v", err)
	}
	if err := player.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := o.Suspend(); err != nil {
		t.Fatalf("Suspend after Close: %v", err)
	}
}
