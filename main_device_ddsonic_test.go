package main

import (
	"testing"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
)

// F9 (#330): where the system manages the output (macOS), a configured
// audio_device or --device is not applied, so the player reports the system
// default and says once, in the status line, that the name was not used. The
// configured value itself is left as it is. Elsewhere it is applied and
// reported as before, without a notice.
func TestStartAudioDevice(t *testing.T) {
	applog.Drain()
	if got := startAudioDevice("", true); got != "" {
		t.Errorf("no device configured: reported %q, want the system default", got)
	}
	if got := applog.Drain(); len(got) != 0 {
		t.Errorf("no device configured, yet the status line got %q", got)
	}

	if got := startAudioDevice("My DAC", false); got != "My DAC" {
		t.Errorf("selectable output: reported %q, want the configured device", got)
	}
	if got := applog.Drain(); len(got) != 0 {
		t.Errorf("selectable output, yet the status line got %q", got)
	}

	if got := startAudioDevice("My DAC", true); got != "" {
		t.Errorf("system-managed output: reported %q, want the system default", got)
	}
	got := applog.Drain()
	want := `Audio device "My DAC" not used: ddsonic uses the macOS system output`
	if len(got) != 1 || got[0].Text != want {
		t.Errorf("status line = %q, want %q", got, want)
	}
	if player.ErrAudioDeviceSystemManaged.Error() != "ddsonic uses the macOS system output" {
		t.Errorf("sentinel = %q", player.ErrAudioDeviceSystemManaged)
	}
}

// The --device option and the device command say in --help that macOS
// chooses the output; elsewhere their help is unchanged.
func TestDeviceUsageNote(t *testing.T) {
	const usage = "audio output device, by name"
	if got := deviceUsage(usage, false); got != usage {
		t.Errorf("selectable output: usage = %q, want it unchanged", got)
	}
	if got, want := deviceUsage(usage, true), usage+"; macOS uses the system output"; got != want {
		t.Errorf("system-managed output: usage = %q, want %q", got, want)
	}
}
