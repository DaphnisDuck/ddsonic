package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/cmd"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/qobuz"
	"github.com/bjarneo/cliamp/external/spotify"
	"github.com/bjarneo/cliamp/external/tidal"
	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/library"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
	"github.com/bjarneo/cliamp/ui/model"
)

func buildApp() *cli.Command {
	rootFlags := []cli.Flag{
		&cli.Float64Flag{Name: "volume", Usage: "startup volume in dB, from " + volumeRange}, // ddsonic: was --vol; the range as enforced (#274)
		&cli.BoolWithInverseFlag{Name: "shuffle", Usage: "shuffle playback"},
		&cli.StringFlag{Name: "repeat", Usage: "repeat mode: off, all, one"},
		&cli.BoolWithInverseFlag{Name: "auto-play", Usage: "start playback immediately"},
		&cli.BoolWithInverseFlag{Name: "simplified", Usage: "simplified playback view (no visualizer or playlist)"},
		&cli.BoolWithInverseFlag{Name: "help-bar", Usage: "show the key-binding hint bar (? still opens the full keymap)", Value: true},
		&cli.BoolWithInverseFlag{Name: "expanded", Usage: "start with the playlist expanded (the Ctrl+X state)"},
		&cli.StringFlag{Name: "provider", Usage: "default provider: cliamp, radio, podcast, navidrome, lyrion, plex, jellyfin, emby, spotify, qobuz, tidal, yandex, audiobookshelf, abs"},
		&cli.StringFlag{Name: "start-theme", Usage: "UI theme name"},
		&cli.StringFlag{Name: "visualizer", Usage: "visualizer mode"},
		&cli.BoolFlag{Name: "visualizer-60fps", Usage: "render visualizer at 60 FPS (higher CPU use)"},
		&cli.StringFlag{Name: "eq", Usage: "EQ preset name"}, // ddsonic: was --eq-preset (#274)
		&cli.IntFlag{Name: "sample-rate", Usage: "output sample rate in Hz (0=auto)", HideDefault: true},
		&cli.IntFlag{Name: "buffer-ms", Usage: "speaker buffer in milliseconds (50-5000)", HideDefault: true},
		&cli.IntFlag{Name: "resample-quality", Usage: "resample quality factor (1-4)", HideDefault: true},
		&cli.IntFlag{Name: "bit-depth", Usage: "FFmpeg transport: 32 (float) or 16 (integer)", HideDefault: true},
		&cli.StringFlag{Name: "device", Usage: "audio output device (use 'list' to show)"}, // ddsonic: was --audio-device (#274)
		&cli.StringFlag{Name: "playlist", Usage: "load a local TOML playlist by name and start playing"},
		&cli.StringFlag{Name: "log-level", Usage: "log level: debug, info, warn, error"},
		&cli.BoolWithInverseFlag{Name: "low-power", Usage: "low-power mode: reduce CPU by lowering UI cadence and disabling visualization"},
		&cli.BoolFlag{Name: "daemon", Aliases: []string{"d"}, Usage: "run headless (no TUI), serving IPC for scripts/Waybar"},
		sleepFlag(), // ddsonic: the sleep timer at startup (sleep_cli_ddsonic.go)
	}

	return &cli.Command{
		Name:                  appmeta.ClientName(), // ddsonic
		Usage:                 "retro terminal music player",
		Version:               version,
		EnableShellCompletion: true,
		Flags:                 rootFlags,
		Action: func(ctx context.Context, c *cli.Command) error {
			if strings.EqualFold(c.String("device"), "list") {
				return listAudioDevices()
			}
			ov, err := overridesFromFlags(c)
			if err != nil {
				return err
			}
			sound, err := chosenSound(c) // ddsonic: --sound (sounds_ddsonic.go, #274)
			if err != nil {
				return err
			}
			return run(ov, c.Args().Slice(), c.Bool("daemon"), c.Bool("visualizer-60fps"), sound)
		},
		Commands: []*cli.Command{
			playlistCommand(),
			historyCommand(),
			setupCommand(),
			spotifyCommand(),
			qobuzCommand(),
			tidalCommand(),
			ipcSimpleCommand("play", "resume playback"),
			ipcSimpleCommand("pause", "pause playback"),
			ipcSimpleCommand("toggle", "play/pause toggle"),
			ipcSimpleCommand("next", "next track"),
			ipcSimpleCommand("prev", "previous track"),
			ipcSimpleCommand("stop", "stop playback"),
			statusCommand(),
			volumeCommand(),
			seekCommand(),
			queueCommand(),
			themeCommand(),
			visCommand(),
			shuffleCommand(),
			repeatCommand(),
			speedCommand(),
			eqCommand(),
			deviceCommand(),
			sleepCommand(), // ddsonic: the sleep timer (sleep_cli_ddsonic.go)
			remoteCommand(),
		},
	}
}

func listAudioDevices() error {
	devices, err := player.ListAudioDevices()
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		fmt.Println("No audio output devices found.")
	} else {
		for _, d := range devices {
			marker := "  "
			if d.Active {
				marker = "* "
			}
			fmt.Printf("%s%-50s %s\n", marker, d.Description, d.Name)
		}
	}
	return nil
}

func overridesFromFlags(c *cli.Command) (config.Overrides, error) {
	var ov config.Overrides
	if c.IsSet("volume") {
		v := c.Float64("volume")
		// ddsonic (#274 §10.7, §12): refused outside the fixed range, not clamped.
		if !inVolumeRange(v) {
			return ov, fmt.Errorf("--volume takes a number of dB from %s (got %v)", volumeRange, v)
		}
		ov.Volume = &v
	}
	if c.IsSet("shuffle") {
		v := c.Bool("shuffle")
		ov.Shuffle = &v
	}
	if c.IsSet("repeat") {
		v := strings.ToLower(c.String("repeat"))
		switch v {
		case "off", "all", "one":
			ov.Repeat = &v
		default:
			return ov, fmt.Errorf("--repeat must be off, all, or one (got %q)", v)
		}
	}
	if c.IsSet("auto-play") {
		v := c.Bool("auto-play")
		ov.Play = &v
	}
	if c.IsSet("simplified") {
		v := c.Bool("simplified")
		ov.Simplified = &v
	}
	if c.IsSet("help-bar") {
		v := !c.Bool("help-bar")
		ov.HideHelpBar = &v
	}
	if c.IsSet("expanded") {
		v := c.Bool("expanded")
		ov.Expanded = &v
	}
	if c.IsSet("provider") {
		v := strings.ToLower(c.String("provider"))
		if v == "abs" {
			v = "audiobookshelf"
		}
		switch v {
		case "cliamp", "radio", "podcast", "navidrome", "lyrion", "spotify", "qobuz", "tidal", "plex", "jellyfin", "emby", "audiobookshelf", "yandex":
			ov.Provider = &v
		default:
			return ov, fmt.Errorf("--provider must be cliamp, radio, podcast, navidrome, lyrion, spotify, qobuz, tidal, plex, jellyfin, emby, audiobookshelf, or yandex (got %q)", v)
		}
	}
	if c.IsSet("start-theme") {
		v := c.String("start-theme")
		ov.Theme = &v
	}
	if c.IsSet("visualizer") {
		v := c.String("visualizer")
		ov.Visualizer = &v
	}
	if c.IsSet("eq") {
		v := c.String("eq")
		ov.EQPreset = &v
	}
	if c.IsSet("sample-rate") {
		v := int(c.Int("sample-rate"))
		ov.SampleRate = &v
	}
	if c.IsSet("buffer-ms") {
		v := int(c.Int("buffer-ms"))
		ov.BufferMs = &v
	}
	if c.IsSet("resample-quality") {
		v := int(c.Int("resample-quality"))
		ov.ResampleQuality = &v
	}
	if c.IsSet("bit-depth") {
		v := int(c.Int("bit-depth"))
		ov.BitDepth = &v
	}
	if c.IsSet("device") {
		v := c.String("device")
		ov.AudioDevice = &v
	}
	if c.IsSet("playlist") {
		v := c.String("playlist")
		ov.Playlist = &v
	}
	if c.IsSet("log-level") {
		v := c.String("log-level")
		if _, err := applog.ParseLevel(v); err != nil {
			return ov, fmt.Errorf("--log-level: %w", err)
		}
		ov.LogLevel = &v
	}
	if c.IsSet("low-power") {
		v := c.Bool("low-power")
		ov.LowPower = &v
	}
	ov.Sleep = sleepOverride(c) // ddsonic (sleep_cli_ddsonic.go)
	return ov, nil
}

func setupCommand() *cli.Command {
	return &cli.Command{
		Name:  "setup",
		Usage: "interactive wizard to configure remote providers",
		Description: "Walks through configuring Navidrome, Plex, Jellyfin, Spotify,\n" +
			"Qobuz, Tidal, and Audiobookshelf. Validates\n" +
			"connections and writes ~/.config/cliamp/config.toml.",

		Action: func(ctx context.Context, c *cli.Command) error {
			return cmd.Setup()
		},
	}
}

func spotifyCommand() *cli.Command {
	return providerCredsCommand("spotify", "Spotify", spotify.CredsPath, spotify.DeleteCreds)
}

func qobuzCommand() *cli.Command {
	return providerCredsCommand("qobuz", "Qobuz", qobuz.CredsPath, qobuz.DeleteCreds)
}

func tidalCommand() *cli.Command {
	cmd := providerCredsCommand("tidal", "Tidal", tidal.CredsPath, tidal.DeleteCreds)
	cmd.Commands = append(cmd.Commands, &cli.Command{
		Name:      "probe",
		Usage:     "print sanitized playback diagnostics for each quality tier (no tokens or signed URLs)",
		ArgsUsage: "[search query]",
		Action: func(ctx context.Context, c *cli.Command) error {
			query := strings.Join(c.Args().Slice(), " ")
			if query == "" {
				query = "Random Access Memories Get Lucky"
			}
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("config: %w", err)
			}
			probeCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			return tidal.Probe(probeCtx, os.Stdout, query, cfg.Tidal.ClientID, cfg.Tidal.ClientSecret)
		},
	})
	return cmd
}

// providerCredsCommand builds the `cliamp <provider> reset` subcommand shared
// by providers that cache OAuth credentials on disk.
func providerCredsCommand(key, display string, credsPath func() (string, error), deleteCreds func() (bool, error)) *cli.Command {
	return &cli.Command{
		Name:  key,
		Usage: "manage " + display + " integration",
		Commands: []*cli.Command{
			{
				Name:  "reset",
				Usage: "clear stored " + display + " credentials and force re-authentication",
				Action: func(ctx context.Context, c *cli.Command) error {
					path, err := credsPath()
					if err != nil {
						return fmt.Errorf("locate credentials: %w", err)
					}
					removed, err := deleteCreds()
					if err != nil {
						return fmt.Errorf("remove credentials: %w", err)
					}
					if !removed {
						fmt.Printf("No stored %s credentials to remove.\n", display)
						return nil
					}
					fmt.Printf("Removed %s\n", path)
					fmt.Printf("Restart %s and open %s to sign in again.\n", appmeta.ClientName(), display) // ddsonic
					return nil
				},
			},
		},
	}
}

func playlistCommand() *cli.Command {
	return &cli.Command{
		Name:  "playlist",
		Usage: "manage local playlists",
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list playlists with track counts",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.PlaylistList()
				},
			},
			{
				Name:      "create",
				Usage:     "create a new playlist, optionally from files/directories or directory sources",
				ArgsUsage: "\"Name\" [file|dir ...]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "ssh", Usage: "SSH host for remote directory walking"},
					&cli.StringSliceFlag{Name: "dir", Usage: "reference a directory as a [[dir]] source (repeatable)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("playlist name is required")
					}
					name := c.Args().First()
					paths := c.Args().Slice()[1:]
					return cmd.PlaylistCreate(name, paths, c.String("ssh"), c.StringSlice("dir"))
				},
			},
			{
				Name:      "rename",
				Usage:     "rename a playlist",
				ArgsUsage: "\"Old\" \"New\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 2 {
						return fmt.Errorf("usage: cliamp playlist rename \"Old\" \"New\"")
					}
					args := c.Args().Slice()
					return cmd.PlaylistRename(args[0], args[1])
				},
			},
			{
				Name:      "add",
				Usage:     "append tracks or directory sources to an existing playlist",
				ArgsUsage: "\"Name\" [file|dir ...]",
				Flags: []cli.Flag{
					&cli.StringSliceFlag{Name: "dir", Usage: "add a directory as a [[dir]] source (repeatable)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist add \"Name\" file1 [file2 ...] [--dir dir]")
					}
					name := c.Args().First()
					paths := c.Args().Slice()[1:]
					return cmd.PlaylistAdd(name, paths, c.StringSlice("dir"))
				},
			},
			{
				Name:      "dirs",
				Usage:     "list directory sources referenced by a playlist",
				ArgsUsage: "\"Name\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist dirs \"Name\"")
					}
					return cmd.PlaylistDirs(c.Args().First())
				},
			},
			{
				Name:      "show",
				Usage:     "display tracks in a playlist",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "json", Usage: "machine-readable JSON output"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist show \"Name\" [--json]")
					}
					return cmd.PlaylistShow(c.Args().First(), c.Bool("json"))
				},
			},
			{
				Name:      "remove",
				Usage:     "remove a track by index",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "index", Usage: "track index (1-based)", Required: true},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist remove \"Name\" --index N")
					}
					return cmd.PlaylistRemove(c.Args().First(), int(c.Int("index")))
				},
			},
			{
				Name:      "delete",
				Usage:     "delete an entire playlist",
				ArgsUsage: "\"Name\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist delete \"Name\"")
					}
					return cmd.PlaylistDelete(c.Args().First())
				},
			},
			{
				Name:      "dedupe",
				Usage:     "remove duplicate tracks by exact path",
				ArgsUsage: "\"Name\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist dedupe \"Name\"")
					}
					return cmd.PlaylistDedupe(c.Args().First())
				},
			},
			{
				Name:      "sort",
				Usage:     "sort a playlist in place",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "by", Usage: "sort key: track, title, artist, album, artist+album, path", Value: "title"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist sort \"Name\" --by album")
					}
					return cmd.PlaylistSort(c.Args().First(), c.String("by"))
				},
			},
			{
				Name:      "doctor",
				Usage:     "report missing local files in playlists",
				ArgsUsage: "[Name]",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "fix", Usage: "prune missing local files"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					name := ""
					if c.Args().Len() > 0 {
						name = c.Args().First()
					}
					return cmd.PlaylistDoctor(name, c.Bool("fix"))
				},
			},
			{
				Name:      "export",
				Usage:     "export a playlist as M3U or PLS",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "format", Usage: "format: m3u or pls", Value: "m3u"},
					&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "output file (default stdout)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist export \"Name\" [--format m3u|pls] [-o file]")
					}
					return cmd.PlaylistExport(c.Args().First(), c.String("format"), c.String("output"))
				},
			},
			{
				Name:      "import",
				Usage:     "import a local M3U or PLS file",
				ArgsUsage: "file.m3u",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "name", Usage: "playlist name (default: file basename)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist import file.m3u [--name Name]")
					}
					return cmd.PlaylistImport(c.Args().First(), c.String("name"))
				},
			},
			{
				Name:      "bookmark",
				Usage:     "toggle bookmark on a track by index",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "index", Usage: "track index (1-based)", Required: true},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist bookmark \"Name\" --index N")
					}
					return cmd.PlaylistBookmark(c.Args().First(), int(c.Int("index")))
				},
			},
			{
				Name:  "bookmarks",
				Usage: "list all bookmarked tracks across playlists",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.PlaylistBookmarks()
				},
			},
			{
				Name:      "enrich",
				Usage:     "probe duration and album metadata for SSH tracks",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "source", Usage: "source: metadata, path", Value: "path"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp playlist enrich \"Name\" --source metadata")
					}
					return cmd.PlaylistEnrich(c.Args().First(), c.String("source"))
				},
			},
		},
	}
}

func historyCommand() *cli.Command {
	return &cli.Command{
		Name:  "history",
		Usage: "show recently played tracks",
		// ddsonic: the history is at Local → Recently Played (#324, #318).
		Description: "Lists tracks that have been played past the scrobble threshold.\n" +
			"Browse the same data inside the TUI under Local → Recently Played.",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "limit", Usage: "max entries to show (0 = all)", Value: 50},
			&cli.BoolFlag{Name: "json", Usage: "machine-readable JSON output"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			return cmd.HistoryShow(int(c.Int("limit")), c.Bool("json"))
		},
		Commands: []*cli.Command{
			{
				Name:  "clear",
				Usage: "delete the history file",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.HistoryClear()
				},
			},
		},
	}
}

// ipcSimpleCommand creates a fire-and-forget IPC command (play, pause, etc.).
func ipcSimpleCommand(name, usage string) *cli.Command {
	return &cli.Command{
		Name:  name,
		Usage: usage,
		Action: func(ctx context.Context, c *cli.Command) error {
			_, err := ipcSend(name, ipc.Request{})
			return err
		},
	}
}

func statusCommand() *cli.Command {
	return &cli.Command{
		Name:  "status",
		Usage: "show current playback state",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "machine-readable JSON output"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			snapshot, err := ipcState()
			if err != nil {
				return err
			}
			resp := stateResult(snapshot)
			if c.Bool("json") {
				enc := json.NewEncoder(os.Stdout)
				enc.SetIndent("", "  ")
				return enc.Encode(resp)
			}
			state := resp.State
			if state == "" {
				state = "stopped"
			}
			fmt.Printf("State: %s\n", library.CleanText(state))
			if resp.Track != nil {
				fmt.Printf("Track: %s\n", library.CleanText(resp.Track.Title))
				if resp.Track.Artist != "" {
					fmt.Printf("Artist: %s\n", library.CleanText(resp.Track.Artist))
				}
				// ddsonic (Homeward §17, #274): the source of what is
				// playing or paused, as the SRC row names it; none when
				// stopped or unknown. --json stays the snapshot.
				if state == "playing" || state == "paused" {
					if source := model.PlaybackSource(*resp.Track); source != "" {
						fmt.Printf("Source: %s\n", library.CleanText(source))
					}
				}
			}
			if resp.Duration > 0 {
				fmt.Printf("Position: %.0f / %.0f sec\n", resp.Position, resp.Duration)
			}
			fmt.Printf("Volume: %.0f dB\n", resp.Volume)
			if resp.Shuffle != nil {
				if *resp.Shuffle {
					fmt.Println("Shuffle: on")
				} else {
					fmt.Println("Shuffle: off")
				}
			}
			if resp.Repeat != "" {
				fmt.Printf("Repeat: %s\n", library.CleanText(resp.Repeat))
			}
			// ddsonic: no Mono line; mono isn't a ddsonic feature.
			if resp.Speed > 0 {
				fmt.Printf("Speed: %.2fx\n", resp.Speed)
			}
			if resp.EQPreset != "" {
				fmt.Printf("EQ: %s\n", library.CleanText(resp.EQPreset))
			}
			return nil
		},
	}
}

func volumeCommand() *cli.Command {
	return &cli.Command{
		Name:      "volume",
		Usage:     "adjust volume in dB",
		ArgsUsage: "<dB>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp volume <dB>")
			}
			db, err := strconv.ParseFloat(c.Args().First(), 64)
			if err != nil {
				return fmt.Errorf("invalid volume value %q", c.Args().First())
			}
			_, err = ipcSend("volume", ipc.Request{Value: db})
			return err
		},
	}
}

func seekCommand() *cli.Command {
	return &cli.Command{
		Name:      "seek",
		Usage:     "seek by a relative offset in seconds",
		ArgsUsage: "<seconds>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp seek <seconds>")
			}
			secs, err := strconv.ParseFloat(c.Args().First(), 64)
			if err != nil {
				return fmt.Errorf("invalid seek value %q", c.Args().First())
			}
			_, err = ipcSend("seek", ipc.Request{Value: secs})
			return err
		},
	}
}

func queueCommand() *cli.Command {
	return &cli.Command{
		Name:      "queue",
		Usage:     "queue a track for playback",
		ArgsUsage: "</path/to/file.mp3>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp queue /path/to/file.mp3")
			}
			_, err := ipcSend("queue", ipc.Request{Path: c.Args().First()})
			return err
		},
	}
}

func themeCommand() *cli.Command {
	return &cli.Command{
		Name:      "theme",
		Usage:     "set or list UI themes",
		ArgsUsage: "<name|list>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp theme <name|list>")
			}
			if strings.EqualFold(c.Args().First(), "list") {
				themes := theme.LoadAll()
				for _, t := range themes {
					fmt.Printf("  %s\n", t.Name)
				}
				return nil
			}
			_, err := ipcSend("theme", ipc.Request{Name: c.Args().First()})
			if err != nil {
				return err
			}
			fmt.Printf("Theme: %s\n", c.Args().First())
			return nil
		},
	}
}

func visCommand() *cli.Command {
	return &cli.Command{
		Name:      "vis",
		Usage:     "set or list visualizer modes",
		ArgsUsage: "<name|next|list>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp vis <name|next|list>")
			}
			if strings.EqualFold(c.Args().First(), "list") {
				var active string
				if snapshot, err := ipcState(); err == nil {
					active = snapshot.Visualizer
				} else if socketPathTooLong(err) { // ddsonic: that is not "not running"
					return err
				} else {
					fmt.Fprintf(os.Stderr, "(%s not running — active marker unavailable)\n", appmeta.ClientName()) // ddsonic
				}
				for _, name := range ui.PublicVisModeNames() { // ddsonic: without the hidden modes
					marker := "  "
					if strings.EqualFold(name, active) {
						marker = "* "
					}
					fmt.Printf("%s%s\n", marker, name)
				}
				return nil
			}
			resp, err := ipcSend("vis", ipc.Request{Name: c.Args().First()})
			if err != nil {
				return err
			}
			fmt.Printf("Visualizer: %s\n", resp.Visualizer)
			return nil
		},
	}
}

func shuffleCommand() *cli.Command {
	return &cli.Command{
		Name:      "shuffle",
		Usage:     "toggle or set shuffle mode",
		ArgsUsage: "[on|off|toggle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			name := "toggle"
			if c.Args().Len() > 0 {
				name = strings.ToLower(c.Args().First())
			}
			if err := checkModeName("shuffle", name); err != nil { // ddsonic
				return err
			}
			resp, err := ipcSend("shuffle", ipc.Request{Name: name})
			if err != nil {
				return err
			}
			if resp.Shuffle != nil && *resp.Shuffle {
				fmt.Println("Shuffle: on")
			} else {
				fmt.Println("Shuffle: off")
			}
			return nil
		},
	}
}

func repeatCommand() *cli.Command {
	return &cli.Command{
		Name:      "repeat",
		Usage:     "set or cycle repeat mode",
		ArgsUsage: "[off|all|one|cycle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			name := "cycle"
			if c.Args().Len() > 0 {
				name = strings.ToLower(c.Args().First())
			}
			if err := checkModeName("repeat", name); err != nil { // ddsonic
				return err
			}
			resp, err := ipcSend("repeat", ipc.Request{Name: name})
			if err != nil {
				return err
			}
			fmt.Printf("Repeat: %s\n", resp.Repeat)
			return nil
		},
	}
}

func speedCommand() *cli.Command {
	return &cli.Command{
		Name:      "speed",
		Usage:     "set playback speed (0.25-2.0)",
		ArgsUsage: "<ratio>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp speed <ratio>  (e.g. 1.0, 1.5, 0.75)")
			}
			ratio, err := strconv.ParseFloat(c.Args().First(), 64)
			if err != nil {
				return fmt.Errorf("invalid speed %q", c.Args().First())
			}
			resp, err := ipcSend("speed", ipc.Request{Value: ratio})
			if err != nil {
				return err
			}
			fmt.Printf("Speed: %.2fx\n", resp.Speed)
			return nil
		},
	}
}

// ddsonic: presets only. The individual-band control (--band) was retired
// from the command line (#302), and a blank name is refused here because the
// player reads an eq request without a name as "set band 0".
func eqCommand() *cli.Command {
	return &cli.Command{
		Name:      "eq",
		Usage:     "set EQ preset",
		ArgsUsage: "<preset>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if strings.TrimSpace(c.Args().First()) == "" {
				return fmt.Errorf("usage: cliamp eq <preset>  (e.g. Flat, Rock, Pop, Jazz)")
			}
			resp, err := ipcSend("eq", ipc.Request{Name: c.Args().First()})
			if err != nil {
				return err
			}
			fmt.Printf("EQ: %s\n", resp.EQPreset)
			return nil
		},
	}
}

func deviceCommand() *cli.Command {
	return &cli.Command{
		Name:      "device",
		Usage:     "switch audio output device",
		ArgsUsage: "<name|list>",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return fmt.Errorf("usage: cliamp device <name|list>")
			}
			if strings.EqualFold(c.Args().First(), "list") {
				resp, err := ipcSend("device", ipc.Request{Name: "list"})
				if err != nil {
					return err
				}
				fmt.Println(resp.Device)
				return nil
			}
			resp, err := ipcSend("device", ipc.Request{Name: c.Args().First()})
			if err != nil {
				return err
			}
			fmt.Printf("Audio device: %s\n", resp.Device)
			return nil
		},
	}
}

func remoteCommand() *cli.Command {
	return &cli.Command{
		Name:  "remote",
		Usage: "use the version 2 IPC API",
		Commands: []*cli.Command{
			{
				Name:  "state",
				Usage: "print the complete runtime snapshot as JSON",
				Action: func(ctx context.Context, c *cli.Command) error {
					response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{ID: json.RawMessage(`"cliamp"`), Method: "state.get"})
					if err != nil {
						return userIPCError(err)
					}
					return printV2Response(response)
				},
			},
			{
				Name:  "capabilities",
				Usage: "print available v2 operations as JSON",
				Action: func(ctx context.Context, c *cli.Command) error {
					response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{ID: json.RawMessage(`"cliamp"`), Method: "capabilities"})
					if err != nil {
						return userIPCError(err)
					}
					return printV2Response(response)
				},
			},
			{
				Name:      "call",
				Usage:     "submit a v2 operation",
				ArgsUsage: "<operation>",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "params", Usage: "JSON object passed as operation parameters", Value: "{}"},
					&cli.BoolFlag{Name: "wait", Usage: "wait for a submitted job to finish"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp remote call <operation> [--params '{}']")
					}
					params := json.RawMessage(c.String("params"))
					if !json.Valid(params) {
						return fmt.Errorf("--params must be a JSON value")
					}
					response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{
						ID:        json.RawMessage(`"cliamp"`),
						Method:    "operation.submit",
						Operation: c.Args().First(),
						Params:    params,
					})
					if err != nil {
						return userIPCError(err)
					}
					if err := v2ResponseError(response); err != nil {
						return err
					}
					if c.Bool("wait") && response.Job != nil {
						response, err = waitForV2Job(ctx, response.Job.ID)
						if err != nil {
							return err
						}
					}
					return printV2Response(response)
				},
			},
			{
				Name:      "job",
				Usage:     "print a v2 job",
				ArgsUsage: "<job-id>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp remote job <job-id>")
					}
					response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{ID: json.RawMessage(`"cliamp"`), Method: "job.get", JobID: c.Args().First()})
					if err != nil {
						return userIPCError(err)
					}
					return printV2Response(response)
				},
			},
			{
				Name:      "cancel",
				Usage:     "cancel a v2 job",
				ArgsUsage: "<job-id>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp remote cancel <job-id>")
					}
					response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{ID: json.RawMessage(`"cliamp"`), Method: "job.cancel", JobID: c.Args().First()})
					if err != nil {
						return userIPCError(err)
					}
					return printV2Response(response)
				},
			},
			{
				Name:      "events",
				Usage:     "stream v2 runtime events as NDJSON",
				ArgsUsage: "<topic> [topic...]",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return fmt.Errorf("usage: cliamp remote events runtime.state [runtime.job]")
					}
					stream, err := ipc.SubscribeV2(ipc.DefaultSocketPath(), json.RawMessage(`"cliamp"`), c.Args().Slice())
					if err != nil {
						return userIPCError(err)
					}
					defer stream.Close()
					encoder := json.NewEncoder(os.Stdout)
					for {
						select {
						case <-ctx.Done():
							return nil
						default:
						}
						event, err := stream.Next()
						if err != nil {
							return err
						}
						if err := encoder.Encode(event); err != nil {
							return err
						}
					}
				},
			},
		},
	}
}

func printV2Response(response ipc.V2Response) error {
	if err := v2ResponseError(response); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(response)
}

func v2ResponseError(response ipc.V2Response) error {
	if response.OK {
		return nil
	}
	if response.Error == nil {
		return fmt.Errorf("remote operation failed")
	}
	if response.Error.Detail != "" {
		return fmt.Errorf("remote operation failed (%s): %s (%s)", response.Error.Code, response.Error.Message, response.Error.Detail)
	}
	return fmt.Errorf("remote operation failed (%s): %s", response.Error.Code, response.Error.Message)
}

// v2JobError is a failed job's message, with the job's error for a command
// to examine (errors.As). ddsonic: the theme command names a theme the
// player could not find.
type v2JobError struct {
	text string
	err  *ipc.V2Error
}

func (e v2JobError) Error() string { return e.text }
func (e v2JobError) Unwrap() error { return e.err }

func waitForV2Job(ctx context.Context, jobID string) (ipc.V2Response, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{ID: json.RawMessage(`"cliamp"`), Method: "job.get", JobID: jobID})
		if err != nil {
			return ipc.V2Response{}, userIPCError(err)
		}
		if err := v2ResponseError(response); err != nil {
			return ipc.V2Response{}, err
		}
		if response.Job != nil {
			switch response.Job.State {
			case ipc.JobSucceeded:
				return response, nil
			case ipc.JobFailed, ipc.JobCanceled:
				if response.Job.Error != nil {
					if response.Job.Error.Detail != "" {
						return ipc.V2Response{}, v2JobError{fmt.Sprintf("job %s (%s): %s (%s)", response.Job.State, response.Job.Error.Code, response.Job.Error.Message, response.Job.Error.Detail), response.Job.Error}
					}
					return ipc.V2Response{}, v2JobError{fmt.Sprintf("job %s (%s): %s", response.Job.State, response.Job.Error.Code, response.Job.Error.Message), response.Job.Error}
				}
				return ipc.V2Response{}, fmt.Errorf("job %s", response.Job.State)
			}
		}
		select {
		case <-ctx.Done():
			return ipc.V2Response{}, ctx.Err()
		case <-ticker.C:
		}
	}
}
