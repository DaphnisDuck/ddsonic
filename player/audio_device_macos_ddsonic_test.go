//go:build darwin && !ios && cgo

package player

import (
	"errors"
	"testing"
)

// F9 (#330): on macOS the system chooses this player's output. Neither a
// start device nor a switch may change the system default output, which every
// other application shares, and a switch fails truthfully. The checks read
// the default before and after; they hold with no output device at all (a
// hosted runner) and claim nothing about routing on physical hardware.

func defaultOutputName(t *testing.T) string {
	t.Helper()
	devices, err := ListAudioDevices()
	if err != nil {
		t.Skipf("Core Audio lists no devices here: %v", err)
	}
	for _, d := range devices {
		if d.Active {
			return d.Name
		}
	}
	return ""
}

// candidates are names to try: every listed output, by UID and by name, and
// one that names no device.
func candidates(t *testing.T) []string {
	t.Helper()
	names := []string{"ddsonic-no-such-device"}
	devices, _ := ListAudioDevices()
	for _, d := range devices {
		names = append(names, d.Name, d.Description)
	}
	return names
}

func TestMacOSOutputIsSystemManaged(t *testing.T) {
	if !SystemManagedOutput() {
		t.Fatal("SystemManagedOutput() = false on macOS")
	}
}

func TestMacOSSwitchNeverChangesSystemDefault(t *testing.T) {
	before := defaultOutputName(t)
	for _, name := range candidates(t) {
		err := SwitchAudioDevice(name)
		if !errors.Is(err, ErrAudioDeviceSystemManaged) {
			t.Errorf("SwitchAudioDevice(%q) = %v, want ErrAudioDeviceSystemManaged", name, err)
		}
		if after := defaultOutputName(t); after != before {
			t.Fatalf("SwitchAudioDevice(%q) changed the system default output from %q to %q", name, before, after)
		}
	}
}

func TestMacOSStartDeviceNeverChangesSystemDefault(t *testing.T) {
	before := defaultOutputName(t)
	for _, name := range candidates(t) {
		cleanup := PrepareAudioDevice(name)
		if after := defaultOutputName(t); after != before {
			cleanup()
			t.Fatalf("PrepareAudioDevice(%q) changed the system default output from %q to %q", name, before, after)
		}
		cleanup()
		if after := defaultOutputName(t); after != before {
			t.Fatalf("PrepareAudioDevice(%q) cleanup changed the system default output from %q to %q", name, before, after)
		}
	}
}
