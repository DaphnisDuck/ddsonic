// Package config handles loading user configuration from ~/.config/cliamp/config.toml.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
)

// maxVisRows caps the configurable visualizer height. The layout shrinks the
// value further when the terminal cannot spare the rows.
const maxVisRows = 40

// configPath returns the path to the config file.
func configPath() (string, error) {
	dir, err := appdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// parseString trims surrounding quotes from a TOML string value and, if the
// result is exactly $NAME or ${NAME}, replaces it with the value of that
// environment variable (or "" when unset). Mixed values containing other
// characters are left untouched, so literal '$' in passwords is preserved.
func parseString(s string) string {
	s = unquote(s) // ddsonic: one pair of quotes, not every quote at the ends (#75)
	if len(s) < 2 || s[0] != '$' {
		return s
	}
	name := s[1:]
	if name[0] == '{' {
		if name[len(name)-1] != '}' {
			return s
		}
		name = name[1 : len(name)-1]
	}
	if !isEnvName(name) {
		return s
	}
	return os.Getenv(name)
}

func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_':
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// NavidromeConfig holds credentials for a Navidrome/Subsonic server.
// All three fields must be non-empty for a client to be constructed.
type NavidromeConfig struct {
	URL              string // e.g. "https://music.example.com"
	User             string
	Password         string
	Format           string // requested stream format; empty lets the server decide, "raw" requests the original
	BrowseSort       string // album browse sort order, e.g. "alphabeticalByName"
	ScrobbleDisabled bool   // true only when "scrobble = false" is explicitly set
}

// IsSet reports whether all three Navidrome credentials are present.
func (n NavidromeConfig) IsSet() bool {
	return n.URL != "" && n.User != "" && n.Password != ""
}

// LyrionConfig holds settings for a Lyrion Music Server (LMS) instance.
// User and Password are optional — they are only needed when the server has
// password protection enabled.
type LyrionConfig struct {
	URL      string // e.g. "http://nas.local:9000"
	User     string
	Password string
	// ShowUnplayable includes tracks and playlists contributed by LMS server
	// plugins, which the server cannot stream to cliamp. Hidden by default.
	ShowUnplayable bool
}

// IsSet reports whether a Lyrion server URL is configured. Credentials are
// optional, so the URL alone is enough to construct a client.
func (l LyrionConfig) IsSet() bool {
	return l.URL != ""
}

// SpotifyConfig holds settings for the Spotify provider. Requires a Spotify
// Premium account. If client_id is empty, a built-in fallback (the librespot
// keymaster ID) is used so search and catalog endpoints work even for users
// who never registered their own developer app — see Spotify's Nov 27, 2024
// dev-mode quota restriction.
type SpotifyConfig struct {
	Disabled bool   // true only when user explicitly sets enabled = false
	Enabled  bool   // true when [spotify] section exists (even without client_id)
	ClientID string // Spotify Developer app client ID (overrides built-in fallback)
	Bitrate  int    // preferred Spotify stream bitrate in kbps
}

// IsSet reports whether the Spotify provider should be shown. Section presence
// is enough — a built-in fallback client_id is used when none is configured.
func (s SpotifyConfig) IsSet() bool {
	return !s.Disabled && s.Enabled
}

// ResolveClientID returns the user's configured client_id, or fallbackID when
// none is set.
func (s SpotifyConfig) ResolveClientID(fallbackID string) string {
	if s.ClientID != "" {
		return s.ClientID
	}
	return fallbackID
}

// QobuzConfig holds settings for the Qobuz provider. Requires a paid Qobuz
// subscription (Studio/Sublime). The app_id, signing secrets and OAuth private
// key are scraped automatically from the Qobuz web player, so no developer
// credentials are needed. Sign-in is an interactive OAuth browser flow.
type QobuzConfig struct {
	Disabled bool // true only when user explicitly sets enabled = false
	Enabled  bool // true when [qobuz] section exists
	Quality  int  // preferred stream format_id: 5 (MP3 320), 6 (FLAC CD), 7 (Hi-Res <=96kHz), 27 (Hi-Res <=192kHz)
}

// IsSet reports whether the Qobuz provider should be shown. Section presence
// is enough; credentials are scraped from the Qobuz web player automatically.
func (q QobuzConfig) IsSet() bool {
	return !q.Disabled && q.Enabled
}

// TidalConfig holds settings for the Tidal provider. Requires a paid Tidal
// subscription (all paid plans include lossless FLAC). Sign-in is an OAuth
// device flow (link.tidal.com) with the configured OAuth client; there is no
// built-in client, so sign-in requires client_id.
type TidalConfig struct {
	Disabled     bool   // true only when user explicitly sets enabled = false
	Enabled      bool   // true when [tidal] section exists
	ClientID     string // OAuth client ID (required to sign in)
	ClientSecret string // OAuth client secret (empty: the client ID is used)
	Quality      string // preferred quality: "low", "high", "lossless", "hires"
}

// IsSet reports whether the Tidal provider should be shown. Section presence
// is enough — built-in fallback client credentials are used when none are set.
func (t TidalConfig) IsSet() bool {
	return !t.Disabled && t.Enabled
}

// RadioConfig holds settings for the built-in Radio provider. Radio is always
// enabled, so this block only tunes it.
type RadioConfig struct {
	// Country is the listener's home country as an ISO 3166-1 alpha-2 code,
	// chosen in Settings → Music Sources → Radio → Home Country. Countries
	// opens with it, and its region, first, and the radio pane lists it.
	// Unset ("", or the "none" an earlier version saved) is no home
	// country; nothing is detected. ddsonic: Omakase V §17.
	Country string
	// Disabled is [radio] enabled = false (config/sources_ddsonic.go).
	Disabled bool
}

// PodcastConfig tunes the always-available public podcast directory.
type PodcastConfig struct {
	Country string // two-letter country code for Apple charts (default "us")
}

// YandexConfig holds settings for the Yandex Music provider.
// The provider is opt-in and authenticates with a personal OAuth token
// obtained from https://oauth.yandex.ru/authorize?response_type=token&client_id=23cabbbdc6cd418abb4b39c32c41195d
type YandexConfig struct {
	Enabled bool   // true only when user explicitly sets enabled = true
	Token   string // personal OAuth token
}

// IsSet reports whether the Yandex provider should be shown.
func (y YandexConfig) IsSet() bool { return y.Enabled && strings.TrimSpace(y.Token) != "" }

// PlexConfig holds credentials for a Plex Media Server.
// Both URL and Token must be non-empty for a client to be constructed.
type PlexConfig struct {
	URL       string   // e.g. "http://192.168.1.10:32400"
	Token     string   // X-Plex-Token
	Libraries []string // optional: restrict to these music library names
}

// IsSet reports whether both Plex credentials are present.
func (p PlexConfig) IsSet() bool {
	return p.URL != "" && p.Token != ""
}

// JellyfinConfig holds credentials for a Jellyfin server.
// URL is required. Authenticate either with Token, or with User+Password.
// UserID is optional and can be discovered lazily.
type JellyfinConfig struct {
	URL      string // e.g. "https://jellyfin.example.com"
	Token    string // API access token
	User     string // optional username for password-based login
	Password string // optional password for password-based login
	UserID   string // optional user id to skip discovery via /Users/Me
}

// IsSet reports whether the Jellyfin provider is configured.
func (j JellyfinConfig) IsSet() bool {
	return j.URL != "" && (j.Token != "" || (j.User != "" && j.Password != ""))
}

// EmbyConfig holds credentials for an Emby server.
// URL is required. Authenticate either with Token, or with User+Password.
// UserID is optional and can be discovered lazily.
type EmbyConfig struct {
	URL      string // e.g. "https://emby.example.com"
	Token    string // API access token
	User     string // optional username for password-based login
	Password string // optional password for password-based login
	UserID   string // optional user id to skip discovery via /Users/Me
}

// IsSet reports whether the Emby provider is configured.
func (e EmbyConfig) IsSet() bool {
	return e.URL != "" && (e.Token != "" || (e.User != "" && e.Password != ""))
}

// AudiobookshelfConfig holds credentials for an Audiobookshelf server.
// URL is required. Authenticate either with Token, or with User+Password.
type AudiobookshelfConfig struct {
	URL       string   // e.g. "https://abs.example.com"
	Token     string   // API key or login token
	User      string   // optional username for password-based login
	Password  string   // optional password for password-based login
	Libraries []string // optional: restrict to these library names
}

// IsSet reports whether the Audiobookshelf provider is configured.
func (a AudiobookshelfConfig) IsSet() bool {
	return a.URL != "" && (a.Token != "" || (a.User != "" && a.Password != ""))
}

// Config holds user preferences loaded from the config file.
type Config struct {
	Volume           float64     // dB, clamped to the player's fixed [-50, +6]; volume_min is retired (#274)
	VisVolumeLinked  bool        // when true, visualizer bar height follows volume; default true
	EQ               [10]float64 // per-band gain in dB, range [-12, +12]
	EQPreset         string      // preset name, or "" for custom
	Repeat           string      // "off", "all", or "one"
	Shuffle          bool
	Mono             bool
	Speed            float64              // playback speed ratio: 0.25–2.0 (default 1.0)
	AutoPlay         bool                 // start playback automatically on launch (radio streams, CLI tracks)
	SeekStepLarge    int                  // seconds for Shift+Left/Right seek jumps
	Provider         string               // default provider: "cliamp", "radio", "podcast", "navidrome", "lyrion", "spotify", "qobuz", "tidal", "plex", "jellyfin", "emby", "audiobookshelf", "soundcloud", "mixcloud", "netease", "yandex" (default "cliamp")
	Theme            string               // theme name, or "" for ANSI default
	Visualizer       string               // visualizer mode name, or "" for default (Bars)
	VisRows          int                  // visualizer height in rows at the full layout tier, or 0 for the built-in default
	SampleRate       int                  // output sample rate: 22050, 44100, 48000, 96000, 192000
	BufferMs         int                  // speaker buffer in milliseconds (50-5000)
	ResampleQuality  int                  // beep resample quality factor (1–4)
	BitDepth         int                  // FFmpeg decoded-audio transport: 16 (s16le) or 32 (f32le, default when absent)
	Simplified       bool                 // simplified playback view: track summary and time strip
	HideHelpBar      bool                 // hide the key-binding hint bar above the status line
	HideSettingsPane bool                 // close the settings pane beside the playlist
	ShowMetadata     bool                 // expand highlighted-track metadata below settings (default false)
	Expanded         bool                 // start with the playlist expanded (the Ctrl+X state)
	PaddingH         int                  // horizontal padding for the UI frame (default 3)
	PaddingV         int                  // vertical padding for the UI frame (default 1)
	AudioDevice      string               // preferred audio output device name (empty = system default)
	Playlist         string               // local TOML playlist name to load on startup
	InitialDirectory string               // initial directory for the file browser
	LyricsOffsetMs   int                  // lyric timestamp adjustment in ms (-10000..10000), applied to all sources
	Navidrome        NavidromeConfig      // optional Navidrome/Subsonic server credentials
	Lyrion           LyrionConfig         // optional Lyrion Music Server (LMS) instance
	Spotify          SpotifyConfig        // optional Spotify provider (requires Premium)
	Qobuz            QobuzConfig          // optional Qobuz provider (requires subscription)
	Tidal            TidalConfig          // optional Tidal provider (requires subscription)
	Plex             PlexConfig           // optional Plex Media Server credentials
	Jellyfin         JellyfinConfig       // optional Jellyfin server credentials
	Emby             EmbyConfig           // optional Emby server credentials
	Audiobookshelf   AudiobookshelfConfig // optional Audiobookshelf server credentials
	Radio            RadioConfig          // built-in Radio provider settings
	Local            LocalConfig          // ddsonic: [local] (config/sources_ddsonic.go)
	Podcast          PodcastConfig        // built-in podcast directory settings
	Yandex           YandexConfig         // Yandex Music provider (opt-in via enabled = true)
	LogLevel         string               // log level: debug, info, warn, error (default "info")
	LowPower         bool                 // reduce CPU by lowering UI cadence and disabling visualization
	Ddsonic          DdsonicConfig        // ddsonic: its own settings (config/ddsonic.go)
}

// defaultConfig returns a Config with sensible defaults.
// SampleRate defaults to 0, which means "auto-detect from the system's default
// output device" (see player.DeviceSampleRate). This ensures USB audio devices
// that require a specific rate (commonly 48 kHz) work out of the box.
func defaultConfig() Config {
	return Config{
		Ddsonic:         defaultDdsonicConfig(), // ddsonic
		VisVolumeLinked: true,
		Repeat:          "off",
		AutoPlay:        false,
		Speed:           1.0,
		SeekStepLarge:   30,
		SampleRate:      0,
		BufferMs:        250,
		ResampleQuality: 4,
		BitDepth:        32, // ddsonic (#330): f32le unless bit_depth says otherwise
		PaddingH:        3,
		PaddingV:        1,
		Spotify:         SpotifyConfig{Bitrate: 320},
		Qobuz:           QobuzConfig{Quality: 6},
		LogLevel:        "info",
	}
}

// Load reads the config file from ~/.config/cliamp/config.toml.
// Returns defaults if the file does not exist.
func Load() (Config, error) {
	cfg := defaultConfig()

	path, err := configPath()
	if err != nil {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	// ddsonic: the file is read as TOML (toml_ddsonic.go, #75); invalid
	// TOML is an error, with the defaults.
	doc, md, err := decodeConfig(path, string(data))
	if err != nil {
		return cfg, err
	}

	section := "" // current [section] header, empty = top-level
	for _, e := range configEntries(doc, md) {
		// Section header: [navidrome], [plex], [plugins.lastfm], etc.
		if e.header {
			section = e.section
			// Mark providers as enabled when their section exists.
			switch section {
			case "yt", "youtube", "ytmusic":
				cfg.Ddsonic.retired("[" + section + "]") // ddsonic: YouTube was retired (config/ddsonic.go)
			case "spotify":
				cfg.Spotify.Enabled = true
			}
			continue
		}

		key, val := e.key, e.val

		switch section {
		case "spotify":
			switch key {
			case "enabled":
				cfg.Spotify.Disabled = strings.ToLower(val) == "false"
			case "client_id":
				cfg.Spotify.ClientID = parseString(val)
			case "bitrate":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.Spotify.Bitrate = v
				}
			case "refresh": // ddsonic: the catalog's sync (#318)
				setRefresh(&cfg.Ddsonic.SpotifyRefresh, val, MinSpotifyRefresh)
			}
		case "local": // ddsonic: config/sources_ddsonic.go
			if key == "enabled" {
				cfg.Local.Disabled = strings.ToLower(val) == "false"
			}
		case "radio":
			switch key {
			case "enabled": // ddsonic: config/sources_ddsonic.go
				cfg.Radio.Disabled = strings.ToLower(val) == "false"
			case "country":
				cfg.Radio.Country = strings.TrimSpace(parseString(val))
			case "directory_refresh": // ddsonic: the Radio Browser directory (#318)
				setRefresh(&cfg.Ddsonic.RadioDirectoryRefresh, val, MinRadioDirectoryRefresh)
			}
		case "":
			if cfg.Ddsonic.parseRootKey(e) { // ddsonic: its own root keys (config/ddsonic.go)
				continue
			}
			switch key {
			case "volume":
				if v, err := strconv.ParseFloat(val, 64); err == nil {
					cfg.Volume = v
				}
			case "vis_volume_linked":
				if v, err := strconv.ParseBool(val); err == nil {
					cfg.VisVolumeLinked = v
				}
			case "repeat":
				val = parseString(val)
				switch strings.ToLower(val) {
				case "all", "one", "off":
					cfg.Repeat = strings.ToLower(val)
				}
			case "shuffle":
				cfg.Shuffle = val == "true"
			case "mono":
				cfg.Mono = val == "true"
			case "auto_play":
				cfg.AutoPlay = val == "true"
			case "seek_large_step_sec":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.SeekStepLarge = v
				}
			case "lyrics_offset_ms":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.LyricsOffsetMs = v
				}
			case "eq":
				cfg.EQ = parseEQ(val)
			case "eq_preset":
				cfg.EQPreset = parseString(val)
			case "theme":
				cfg.Theme = parseString(val)
			case "provider":
				cfg.Provider = strings.ToLower(parseString(val))
				cfg.Ddsonic.retiredProvider(cfg.Provider) // ddsonic
			case "visualizer":
				cfg.Visualizer = parseString(val)
			case "vis_rows":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.VisRows = v
				}
			case "sample_rate":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.SampleRate = v
				}
			case "buffer_ms":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.BufferMs = v
				}
			case "resample_quality":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.ResampleQuality = v
				}
			case "bit_depth":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.BitDepth = v
				}
			case "speed":
				if v, err := strconv.ParseFloat(val, 64); err == nil {
					cfg.Speed = v
				}
			case "simplified":
				cfg.Simplified = val == "true"
			case "hide_help_bar":
				cfg.HideHelpBar = val == "true"
			case "hide_settings_pane":
				cfg.HideSettingsPane = val == "true"
			case "show_metadata":
				cfg.ShowMetadata = val == "true"
			case "expanded":
				cfg.Expanded = strings.ToLower(val) == "true"
			case "audio_device":
				cfg.AudioDevice = parseString(val)
			case "initial_directory":
				cfg.InitialDirectory = parseString(val)
			case "padding_horizontal":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.PaddingH = v
				}
			case "padding_vertical":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.PaddingV = v
				}
			case "log_level":
				lvl := strings.ToLower(parseString(val))
				switch lvl {
				case "debug", "info", "warn", "warning", "error":
					cfg.LogLevel = lvl
				}
			case "low_power":
				cfg.LowPower = strings.ToLower(val) == "true"
			}
		default:
			// ddsonic: root settings come only from the root table (#318).
			// Any other table is read past and kept in the file: an unknown
			// or retired section ([plugins], [ytmusic], [ddmus], the
			// retired [ddsonic], ...), the sections of the providers
			// ddsonic does not ship ([navidrome], [qobuz], [podcast], ...),
			// a subtable of a section read above ([spotify.extra]), a
			// quoted dotted name (["ddsonic.x"]), and an inline table
			// under any key.
			continue
		}
	}

	cfg.clamp()
	return cfg, nil
}

// Save updates only the given key in the existing config file, preserving
// all other content, comments, and formatting. If the key doesn't exist,
// it is appended. If no config file exists, one is created with just that key.
func Save(key, value string) error {
	path, err := configPath()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := LockConfig(path)
	if err != nil {
		return err
	}
	defer unlock()

	value = saveValue(key, value) // ddsonic: what is written is TOML (syntax_ddsonic.go)
	line := fmt.Sprintf("%s = %s", key, value)

	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return fileutil.WriteFileAtomic(path, []byte(line+"\n"), 0o600)
	}

	// ddsonic: a setting the file holds as a table is not replaced.
	if err := RefuseTableSetting(path, data, key); err != nil {
		return err
	}

	// Replace the matching key in the top-level scope (before any
	// [section] header), or insert it before the first header to keep
	// top-level keys together. ddsonic: statements, not lines, so that a
	// value over several lines is replaced whole (#75).
	lines := strings.Split(string(data), "\n")
	insertAt := len(lines)
	found := false
	for _, s := range Statements(lines) {
		if s.Header {
			insertAt = s.Start
			break
		}
		if s.Key == key {
			lines = ReplaceStatement(lines, s, line)
			found = true
			break
		}
	}
	if !found {
		lines = slices.Insert(lines, insertAt, line)
	}

	return WriteSectionUpdate(path, data, []byte(strings.Join(lines, "\n")))
}

// SaveNavidromeSort persists the given album browse sort type to the
// [navidrome] section of the config file. It rewrites the browse_sort key
// in-place, or appends it after the [navidrome] section if not present.
// If no [navidrome] section exists, one is appended along with the key.
func SaveNavidromeSort(sortType string) error {
	return saveSectionValue("navidrome", "browse_sort", strconv.Quote(sortType))
}

// SaveRadioCountry persists the listener's home country in the [radio] section
// so the choice survives a restart. Pass "" to clear it: ddsonic (Omakase V
// §17) saves it empty, unset, as Settings → Radio → Home Country shows it.
func SaveRadioCountry(code string) error {
	return saveSectionValue("radio", "country", strconv.Quote(code))
}

func saveSectionValue(section, key, value string) error {
	return saveSectionEntry(section, key, value, true)
}

// NoSectionError is a refusal to save a key of a section config.toml does
// not hold, by a writer that must not add it (SaveSpotifyRefresh: a
// [spotify] section turns Spotify on). The file is left as it was.
type NoSectionError struct{ Section string }

func (e *NoSectionError) Error() string {
	return "config.toml has no [" + e.Section + "] section"
}

// saveSectionEntry is saveSectionValue; without create, a file or section
// that is not there is refused (NoSectionError) and nothing is written.
func saveSectionEntry(section, key, value string, create bool) error {
	path, err := configPath()
	if err != nil {
		return fmt.Errorf("resolve config path: %w", err)
	}
	if _, err := os.Stat(path); !create && errors.Is(err, fs.ErrNotExist) {
		return &NoSectionError{Section: section} // no folder made for it either
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	unlock, err := LockConfig(path)
	if err != nil {
		return err
	}
	defer unlock()

	line := fmt.Sprintf("%s = %s", key, value)

	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("read config: %w", err)
		}
		if !create {
			return &NoSectionError{Section: section}
		}
		// No file: create with section + key.
		if err := fileutil.WriteFileAtomic(path, []byte("["+section+"]\n"+line+"\n"), 0o600); err != nil {
			return fmt.Errorf("write config: %w", err)
		}
		return nil
	}

	// Replace the key inside the requested section, or add it after the
	// section's last line, or append the section. ddsonic: statements, not
	// lines, so that a value over several lines is replaced whole (#75).
	lines := strings.Split(string(data), "\n")
	if err := RefuseInlineSection(path, lines, section); err != nil {
		return err
	}
	// A broken file may repeat the section: the key is replaced in any of
	// them, and added to the first.
	stmts := Statements(lines)
	inSection, replaced := false, false
	topLevel := true
	for _, s := range stmts {
		if s.Header {
			inSection = strings.EqualFold(s.Name, section)
			topLevel = false
		} else if inSection && s.Key == key {
			lines = ReplaceStatement(lines, s, line)
			replaced = true
			break
		} else if topLevel && isDottedKey(s.Key, section, key) {
			// Written where it is, as it is spelled.
			lines = ReplaceStatement(lines, s, keyText(lines[s.Start])+" = "+value)
			replaced = true
			break
		}
	}
	if !replaced {
		inSection = false
		insertAt := -1
		for _, s := range stmts {
			if s.Header {
				if insertAt >= 0 {
					break // the first section ended
				}
				inSection = strings.EqualFold(s.Name, section)
			}
			if inSection {
				insertAt = s.End
			}
		}
		if insertAt >= 0 {
			lines = slices.Insert(lines, insertAt, line)
		} else if !create {
			return &NoSectionError{Section: section}
		} else {
			lines = append(lines, "["+section+"]", line)
		}
	}

	if err := WriteSectionUpdate(path, data, []byte(strings.Join(lines, "\n"))); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// WriteSectionUpdate writes an edit, of a section or a top-level setting,
// only if it keeps a readable config readable. Already malformed configs
// remain editable for recovery.
func WriteSectionUpdate(path string, original, updated []byte) error {
	if err := checkSyntax(path, updated); err != nil && checkSyntax(path, original) == nil {
		return fmt.Errorf("config.toml unchanged: save would create invalid TOML: %w", err)
	}
	return fileutil.WriteFileAtomic(path, updated, 0o600)
}

// isDottedKey reports whether name, a top-level statement's Key, is key of
// section written as a dotted key (radio.country, radio . "country"), the
// section matched as Load matches it (#210). Key is the decoded key
// (keyName), so a quoted part holding a dot ("radio.country") keeps its
// quotes and is not this key.
func isDottedKey(name, section, key string) bool {
	prefix, ok := strings.CutSuffix(name, "."+key)
	return ok && strings.EqualFold(prefix, section)
}

// keyText is the key of the statement starting on line as it is written,
// without the spaces before its "=": the text before the first "=" that,
// given a value, the parser reads as a statement ("=" may be in a quoted key).
func keyText(line string) string {
	for p := strings.IndexByte(line, '='); p >= 0; {
		if _, _, err := decodeTOML(line[:p] + "= 0"); err == nil {
			return strings.TrimRight(line[:p], " \t")
		}
		next := strings.IndexByte(line[p+1:], '=')
		if next < 0 {
			break
		}
		p += next + 1
	}
	return strings.TrimSpace(line)
}

// PlayerConfig is the subset of player controls needed to apply config.
type PlayerConfig interface {
	SetVolume(db float64)
	SetSpeed(ratio float64)
	SetEQBand(band int, dB float64)
	ToggleMono()
}

// PlaylistConfig is the subset of playlist controls needed to apply config.
type PlaylistConfig interface {
	CycleRepeat()
	ToggleShuffle()
}

// ApplyPlayer applies audio-engine settings from the config.
func (c Config) ApplyPlayer(p PlayerConfig) {
	p.SetVolume(c.Volume)
	if c.Speed != 0 && c.Speed != 1.0 {
		p.SetSpeed(c.Speed)
	}
	// The saved curve always applies first. The caller applies a built-in
	// preset's bands over it; any other name labels this curve, so skipping it
	// here would play, and later save, flat bands instead (D10).
	for i, gain := range c.EQ {
		p.SetEQBand(i, gain)
	}
	if c.Mono {
		p.ToggleMono()
	}
}

// ApplyPlaylist applies playlist-state settings from the config.
func (c Config) ApplyPlaylist(pl PlaylistConfig) {
	switch c.Repeat {
	case "all":
		pl.CycleRepeat() // off -> all
	case "one":
		pl.CycleRepeat() // off -> all
		pl.CycleRepeat() // all -> one
	}
	if c.Shuffle {
		pl.ToggleShuffle()
	}
}

// SeekStepLargeDuration returns the configured Shift+Left/Right seek jump.
func (c Config) SeekStepLargeDuration() time.Duration {
	return time.Duration(c.SeekStepLarge) * time.Second
}

// clamp constrains all Config fields to their valid ranges.
func (c *Config) clamp() {
	c.Volume = max(min(c.Volume, 6), -50) // player.MinVolume..MaxVolume; config cannot import player
	if c.Speed < 0.25 || c.Speed > 2.0 {
		c.Speed = 1.0
	}
	c.SeekStepLarge = max(min(c.SeekStepLarge, 600), 6)
	c.LyricsOffsetMs = max(min(c.LyricsOffsetMs, 10000), -10000)
	c.SampleRate = clampSampleRate(c.SampleRate)
	c.BufferMs = max(min(c.BufferMs, 5000), 50)
	c.ResampleQuality = max(min(c.ResampleQuality, 4), 1)
	c.BitDepth = clampBitDepth(c.BitDepth)
	c.Spotify.Bitrate = clampSpotifyBitrate(c.Spotify.Bitrate)
	c.PaddingH = max(min(c.PaddingH, 10), 0)
	c.PaddingV = max(min(c.PaddingV, 5), 0)
	if c.VisRows != 0 {
		c.VisRows = max(min(c.VisRows, maxVisRows), 1)
	}
	if c.LowPower {
		c.Visualizer = "none"
	}
}

// nearestAllowed returns the value in allowed closest to v.
// allowed must be non-empty.
func nearestAllowed(v int, allowed []int) int {
	best := allowed[0]
	bestDist := abs(v - best)
	for _, a := range allowed[1:] {
		if d := abs(v - a); d < bestDist {
			best = a
			bestDist = d
		}
	}
	return best
}

// clampSampleRate returns the nearest valid sample rate from the allowed set.
// A value of 0 is preserved as-is to signal "auto-detect" to the player.
func clampSampleRate(v int) int {
	if v == 0 {
		return 0 // auto-detect
	}
	return nearestAllowed(v, []int{22050, 44100, 48000, 96000, 192000})
}

// clampBitDepth returns the nearest valid bit depth (16 or 32).
func clampBitDepth(v int) int {
	if v >= 24 {
		return 32
	}
	return 16
}

func clampSpotifyBitrate(v int) int {
	if v <= 0 {
		return 320
	}
	return nearestAllowed(v, []int{96, 160, 320})
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// parseEQ parses a TOML-style array like [0, 1.5, -2, ...] into 10 bands.
func parseEQ(val string) [10]float64 {
	var bands [10]float64
	val = strings.Trim(val, "[]")
	parts := strings.Split(val, ",")
	for i, p := range parts {
		if i >= 10 {
			break
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(p), 64); err == nil {
			bands[i] = max(min(v, 12), -12)
		}
	}
	return bands
}
