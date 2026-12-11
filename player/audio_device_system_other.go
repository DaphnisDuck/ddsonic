// player/audio_device_system_other.go — the output is chosen by this player
// where the platform supports it (see audio_device_macos.go for macOS).

//go:build !darwin || ios || !cgo

package player

// SystemManagedOutput reports whether the system, not this player, chooses
// the output device. It is false here: the platform's PrepareAudioDevice and
// SwitchAudioDevice behave as they always have.
func SystemManagedOutput() bool { return false }
