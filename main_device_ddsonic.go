package main

// ddsonic (#330, F9): where the system chooses the output (macOS, see
// player.SystemManagedOutput), a configured audio_device or --device is not
// applied. The player then reports the system default, says once in the
// status line that the name was not used, and --help says so. The configured
// value is left in config.toml as it is.

import (
	"fmt"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
)

// startAudioDevice is the output device the player reports at start for the
// configured one.
func startAudioDevice(configured string, systemManaged bool) string {
	if configured == "" || !systemManaged {
		return configured
	}
	msg := fmt.Sprintf("Audio device %q not used: %v", configured, player.ErrAudioDeviceSystemManaged)
	applog.Info("%s", msg)
	applog.Status("%s", msg)
	return ""
}

// deviceUsage is the --help text of the --device option or the device
// command.
func deviceUsage(usage string, systemManaged bool) string {
	if !systemManaged {
		return usage
	}
	return usage + "; macOS uses the system output"
}
