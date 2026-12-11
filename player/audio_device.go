package player

import (
	"errors"

	"github.com/bjarneo/cliamp/internal/appmeta"
)

// AudioDevice represents an available audio output device (sink/endpoint).
type AudioDevice struct {
	Index       int
	Name        string // internal identifier (sink name, UID, or device ID)
	Description string // human-readable label
	Active      bool   // true when this is the current default
}

// ErrAudioDeviceNotLive reports that SwitchAudioDevice found the requested
// device but no stream of this player to move to it, so nothing changed. The
// switch fails; a device chosen for the next start (audio_device,
// --audio-device) still applies through PrepareAudioDevice. Only Linux
// returns it.
// ddsonic: replaces the inherited fallback that changed the system default.
var ErrAudioDeviceNotLive = errors.New("no " + appmeta.ClientName() + " audio stream is open to move")

// ErrAudioDeviceSystemManaged reports that the system chooses this player's
// output, so a device cannot be chosen for it: SwitchAudioDevice changes
// nothing, and a device chosen for the start (audio_device, --device) is not
// applied. Only macOS returns it; see SystemManagedOutput.
// ddsonic (#330, F9): replaces the inherited macOS switch and start, which
// changed the system default output for every application.
var ErrAudioDeviceSystemManaged = errors.New(appmeta.ClientName() + " uses the macOS system output")
