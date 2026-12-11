package main

// ddsonic (#274, Omakase III): the preference commands as ddsonic ships
// them. A bare command reads the running player's state (state.get) and
// changes nothing. An explicit value sets the preference through the
// player's existing operation and prints what the player then reports.
// "list" names the choices, without a running player where the choices
// don't depend on it (device, eq, sound, theme; vis marks the active mode
// when a player answers). Names are matched in any case. A value the
// command does not take fails with the accepted ones, before anything is
// sent. ddsonicApp puts these in place of upstream's commands of the same
// names; the IPC operations themselves are unchanged.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/internal/ambient"
	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/library"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
	"github.com/bjarneo/cliamp/ui/model"
)

// Speed limits: the player's own (player.SetSpeed), refused here rather
// than clamped there.
const (
	minSpeed = 0.25
	maxSpeed = 2.0
)

// preferenceCommands are the commands ddsonicApp puts in place of
// upstream's of the same name, and sound, which upstream doesn't have.
func preferenceCommands() []*cli.Command {
	return []*cli.Command{
		shuffleCmd(), repeatCmd(), volumeCmd(), speedCmd(), seekCmd(),
		eqCmd(), themeCmd(), visCmd(), deviceCmd(), soundCmd(),
	}
}

func usageError(format string, a ...any) error {
	return fmt.Errorf("usage: %s "+format, append([]any{appmeta.ClientName()}, a...)...)
}

// printLine writes line to the command's output.
func printLine(c *cli.Command, line string) error {
	_, err := fmt.Fprintln(c.Root().Writer, line)
	return err
}

// query prints line(state) for the running player. It sends no operation.
func query(c *cli.Command, line func(ipc.RuntimeSnapshot) string) error {
	snapshot, err := ipcState()
	if err != nil {
		return err
	}
	return printLine(c, line(snapshot))
}

// modeValue is name as op takes it: lower case, and one of op's names.
// Unlike the protocol, the command line has no blank name; the bare
// command is the query.
func modeValue(op, name string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(name))
	if v == "" || !ipc.ValidModeName(op, v) {
		return "", fmt.Errorf("%s must be %s (got %q)", op, strings.Join(ipc.ModeNames(op), ", "), name)
	}
	return v, nil
}

func shuffleLine(on *bool) string {
	if on != nil && *on {
		return "Shuffle: on"
	}
	return "Shuffle: off"
}

func shuffleCmd() *cli.Command {
	return &cli.Command{
		Name:      "shuffle",
		Usage:     "show shuffle, or turn it on, off, or toggle it",
		ArgsUsage: "[on|off|toggle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string { return shuffleLine(s.Shuffle) })
			case 1:
			default:
				return usageError("shuffle [on|off|toggle]")
			}
			name, err := modeValue("shuffle", c.Args().First())
			if err != nil {
				return err
			}
			resp, err := ipcSendWithContext(ctx, "shuffle", ipc.Request{Name: name})
			if err != nil {
				return err
			}
			return printLine(c, shuffleLine(resp.Shuffle))
		},
	}
}

// repeatLine is the repeat mode in the words the command takes.
func repeatLine(mode string) string {
	return "Repeat: " + strings.ToLower(mode)
}

func repeatCmd() *cli.Command {
	return &cli.Command{
		Name:      "repeat",
		Usage:     "show the repeat mode, or set it: off, all, one, or cycle to the next",
		ArgsUsage: "[off|all|one|cycle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string { return repeatLine(s.Repeat) })
			case 1:
			default:
				return usageError("repeat [off|all|one|cycle]")
			}
			name, err := modeValue("repeat", c.Args().First())
			if err != nil {
				return err
			}
			resp, err := ipcSendWithContext(ctx, "repeat", ipc.Request{Name: name})
			if err != nil {
				return err
			}
			return printLine(c, repeatLine(resp.Repeat))
		},
	}
}

// number parses a finite decimal number: "NaN" and "Inf" are not values.
func number(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// decimal is v as the commands print it: at most two decimal places,
// without trailing zeros.
func decimal(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

func volumeLine(db float64) string { return "Volume: " + decimal(db) + " dB" }

// volumeRange is the player's fixed volume range as the commands name it
// (#274 §12): values outside it are refused, not clamped.
var volumeRange = decimal(player.MinVolume) + " to +" + decimal(player.MaxVolume)

// inVolumeRange reports whether db is a volume the commands accept.
func inVolumeRange(db float64) bool {
	return db >= player.MinVolume && db <= player.MaxVolume // false for NaN
}

func volumeCmd() *cli.Command {
	return &cli.Command{
		Name:      "volume",
		Usage:     "show the volume, or set it in dB, from " + volumeRange,
		ArgsUsage: "[dB]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string { return volumeLine(s.Volume) })
			case 1:
			default:
				return usageError("volume [dB]")
			}
			db, ok := number(c.Args().First())
			if !ok || !inVolumeRange(db) {
				return fmt.Errorf("volume takes a number of dB from %s, such as -6 or 3 (got %q)", volumeRange, c.Args().First())
			}
			resp, err := ipcSendWithContext(ctx, "volume", ipc.Request{Value: db})
			if err != nil {
				return err
			}
			return printLine(c, volumeLine(resp.Volume))
		},
	}
}

func speedLine(ratio float64) string { return fmt.Sprintf("Speed: %.2fx", ratio) }

func speedCmd() *cli.Command {
	return &cli.Command{
		Name:      "speed",
		Usage:     fmt.Sprintf("show the playback speed, or set it as a multiplier from %s to %s", decimal(minSpeed), decimal(maxSpeed)),
		ArgsUsage: "[multiplier]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string { return speedLine(s.Speed) })
			case 1:
			default:
				return usageError("speed [multiplier]")
			}
			ratio, ok := number(c.Args().First())
			if !ok || ratio < minSpeed || ratio > maxSpeed {
				return fmt.Errorf("speed takes a multiplier from %s to %s, such as 0.75 or 1.5 (got %q)", decimal(minSpeed), decimal(maxSpeed), c.Args().First())
			}
			resp, err := ipcSendWithContext(ctx, "speed", ipc.Request{Value: ratio})
			if err != nil {
				return err
			}
			return printLine(c, speedLine(resp.Speed))
		},
	}
}

func seekCmd() *cli.Command {
	return &cli.Command{
		Name:      "seek",
		Usage:     "seek by a relative offset in seconds (negative seeks back)",
		ArgsUsage: "<seconds>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 1 {
				return usageError("seek <seconds>")
			}
			secs, ok := number(c.Args().First())
			if !ok {
				return fmt.Errorf("seek takes a number of seconds, such as 30 or -10 (got %q)", c.Args().First())
			}
			_, err := ipcSendWithContext(ctx, "seek", ipc.Request{Value: secs})
			return err
		},
	}
}

// listLines writes names, indented, one to a line.
func listLines(w io.Writer, names []string) error {
	for _, n := range names {
		if _, err := fmt.Fprintf(w, "  %s\n", n); err != nil {
			return err
		}
	}
	return nil
}

// eqCmd takes the built-in presets and Custom, the saved curve. The
// individual-band control was retired from the command line (#302).
func eqCmd() *cli.Command {
	return &cli.Command{
		Name:      "eq",
		Usage:     "show the EQ preset, set one, or list them",
		ArgsUsage: "[preset|list]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string { return "EQ: " + s.EQPreset })
			case 1:
			default:
				return usageError("eq [preset|list]  (quote a name with a space: eq \"Bass Boost\")")
			}
			arg := strings.TrimSpace(c.Args().First())
			if strings.EqualFold(arg, "list") {
				return listLines(c.Root().Writer, model.EQPresetNames())
			}
			i := slices.IndexFunc(model.EQPresetNames(), func(n string) bool { return strings.EqualFold(n, arg) })
			if i < 0 {
				return fmt.Errorf("no EQ preset is called %q; \"%s eq list\" shows them", c.Args().First(), appmeta.ClientName())
			}
			resp, err := ipcSendWithContext(ctx, "eq", ipc.Request{Name: model.EQPresetNames()[i]})
			if err != nil {
				return err
			}
			return printLine(c, "EQ: "+resp.EQPreset)
		},
	}
}

// withQueryAndBlankCheck gives an upstream command that took a required
// NAME or "list" a bare query (line), and refuses a blank name.
func withQueryAndBlankCheck(cmd *cli.Command, line func(ipc.RuntimeSnapshot) string) *cli.Command {
	action := cmd.Action
	cmd.ArgsUsage = "[" + strings.Trim(cmd.ArgsUsage, "<>") + "]"
	cmd.Action = func(ctx context.Context, c *cli.Command) error {
		switch {
		case c.Args().Len() == 0:
			return query(c, line)
		case c.Args().Len() > 1:
			return usageError("%s %s", cmd.Name, cmd.ArgsUsage)
		case strings.TrimSpace(c.Args().First()) == "":
			return fmt.Errorf("%s takes a name; \"%s %s list\" shows them", cmd.Name, appmeta.ClientName(), cmd.Name)
		}
		return action(ctx, c)
	}
	return cmd
}

// themeCmd prints the theme the player chose, by its own name ("NORD" shows
// as nord, "default" as Default - Terminal colors). The player decides which
// names it finds: it reads the user's themes when asked, so the command line
// does not check the name first.
func themeCmd() *cli.Command {
	upstream := themeCommand()
	list := upstream.Action
	upstream.Action = func(ctx context.Context, c *cli.Command) error {
		name := c.Args().First()
		if strings.EqualFold(name, "list") {
			// Default first, as the t picker, Settings and the theme
			// operation list it: choosing it is the reset to the
			// terminal's colors (Homeward §12).
			fmt.Printf("  %s\n", theme.DefaultName)
			return list(ctx, c)
		}
		resp, err := ipcSend("theme", ipc.Request{Name: name})
		var notFound *ipc.V2Error
		if errors.As(err, &notFound) && notFound.Code == ipc.V2ErrorCodeNotFound {
			return fmt.Errorf("theme %q not found; \"%s theme list\" shows them", name, appmeta.ClientName())
		}
		if err != nil {
			return err
		}
		if resp.Theme != nil && resp.Theme.Name != "" {
			name = resp.Theme.Name
		}
		return printLine(c, "Theme: "+name)
	}
	cmd := withQueryAndBlankCheck(upstream, func(s ipc.RuntimeSnapshot) string {
		if s.Theme == nil {
			return "Theme: "
		}
		return "Theme: " + s.Theme.Name
	})
	cmd.Usage = "show the UI theme, set one, or list them"
	return cmd
}

// visCmd refuses a name the player would not find before sending it: the
// player matches names with ui.StringToVisModeExact, built in, so the same
// match here accepts exactly what it does.
func visCmd() *cli.Command {
	upstream := visCommand()
	set := upstream.Action
	upstream.Action = func(ctx context.Context, c *cli.Command) error {
		name := c.Args().First()
		if !strings.EqualFold(name, "list") && !strings.EqualFold(name, "next") {
			if _, ok := ui.StringToVisModeExact(name); !ok {
				return fmt.Errorf("vis must be next or one of %s (got %q); \"%s vis list\" shows them",
					strings.Join(ui.PublicVisModeNames(), ", "), name, appmeta.ClientName())
			}
		}
		return set(ctx, c)
	}
	cmd := withQueryAndBlankCheck(upstream, func(s ipc.RuntimeSnapshot) string { return "Visualizer: " + s.Visualizer })
	cmd.Usage = "show the visualizer, set one (or the next), or list them"
	return cmd
}

func deviceLine(name string) string {
	if name == "" {
		return "Audio device: system default"
	}
	return "Audio device: " + name
}

func deviceCmd() *cli.Command {
	return &cli.Command{
		Name:      "device",
		Usage:     deviceUsage("show the audio output device, switch to one, or list them", player.SystemManagedOutput()),
		ArgsUsage: "[name|list]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string { return deviceLine(s.Device) })
			case 1:
			default:
				return usageError("device [name|list]")
			}
			name := strings.TrimSpace(c.Args().First())
			switch {
			case strings.EqualFold(name, "list"):
				return listDevices(c.Root().Writer)
			case name == "":
				return fmt.Errorf("device takes a name; \"%s device list\" shows them", appmeta.ClientName())
			}
			resp, err := ipcSendWithContext(ctx, "device", ipc.Request{Name: name})
			if err != nil {
				return err
			}
			return printLine(c, deviceLine(resp.Device))
		},
	}
}

// listDevices lists the system's output devices, as --device list did,
// without a player: * marks the system default.
func listDevices(w io.Writer) error {
	devices, err := player.ListAudioDevices()
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		_, err = fmt.Fprintln(w, "No audio output devices found")
		return err
	}
	for _, d := range devices {
		marker := "  "
		if d.Active {
			marker = "* "
		}
		if _, err := fmt.Fprintf(w, "%s%-50s %s\n", marker, d.Description, d.Name); err != nil {
			return err
		}
	}
	return nil
}

func soundLine(path string) string {
	if s, ok := library.SoundAt(path, offeredAmbientSounds(ambient.Endpoint)); ok {
		return fmt.Sprintf("Sound: %s (%s)", s.ID, s.Title)
	}
	return "Sound: none"
}

// soundCmd is Sounds in the running player: the sound playing, if the
// current track is one; a sound played as Enter on it in Sounds plays it,
// through the v2 track.play operation; and the sounds, listed without a
// player. Nothing is downloaded to choose one.
func soundCmd() *cli.Command {
	return &cli.Command{
		Name:      "sound",
		Usage:     "show the sound playing, play one from Sounds, or list them",
		ArgsUsage: "[name|list]",
		Action: func(ctx context.Context, c *cli.Command) error {
			switch c.Args().Len() {
			case 0:
				return query(c, func(s ipc.RuntimeSnapshot) string {
					if s.Track == nil {
						return soundLine("")
					}
					return soundLine(s.Track.Path)
				})
			case 1:
			default:
				return usageError("sound [name|list]  (quote a name with a space: sound \"Pink noise\")")
			}
			if strings.EqualFold(strings.TrimSpace(c.Args().First()), "list") {
				return listSounds(c.Root().Writer)
			}
			recordings := offeredAmbientSounds(ambient.Endpoint)
			tracks, index, err := library.PickSound(c.Args().First(), recordings)
			if err != nil {
				return err
			}
			t := tracks[index]
			params, err := json.Marshal(map[string]ipc.TrackInfo{"track": {Path: t.Path, Title: t.Title, Album: t.Album, Realtime: t.Realtime}})
			if err != nil {
				return err
			}
			if _, err := ipcSendRaw(ctx, "track.play", params); err != nil {
				return err
			}
			played, _ := library.SoundAt(t.Path, recordings)
			return printLine(c, fmt.Sprintf("Playing sound: %s (%s)", played.ID, played.Title))
		},
	}
}
