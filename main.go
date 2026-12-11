package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/audiobookshelf"
	"github.com/bjarneo/cliamp/external/emby"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/external/lyrion"
	"github.com/bjarneo/cliamp/external/navidrome"
	"github.com/bjarneo/cliamp/external/plex"
	"github.com/bjarneo/cliamp/external/podcast"
	"github.com/bjarneo/cliamp/external/qobuz"
	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/external/radiometa"
	"github.com/bjarneo/cliamp/external/spotify"
	"github.com/bjarneo/cliamp/external/tidal"
	"github.com/bjarneo/cliamp/external/yandex"
	"github.com/bjarneo/cliamp/internal/ambient"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/internal/noise"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/library"
	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/mediactl"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/resolve"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
	"github.com/bjarneo/cliamp/ui/model"
)

// version is set at build time via -ldflags "-X main.version=vX.Y.Z".
var version string

const (
	defaultUIFPS  = 20
	lowPowerUIFPS = 5
)

// isBufferedProviderURL reports whether u is a provider stream endpoint that
// needs the buffered download pipeline rather than the live-stream one. These
// are finite files with a known length, so buffering gives seeking and gapless
// playback.
func isBufferedProviderURL(u string) bool {
	return navidrome.IsSubsonicStreamURL(u) ||
		jellyfin.IsStreamURL(u) ||
		emby.IsStreamURL(u) ||
		plex.IsStreamURL(u) ||
		qobuz.IsStreamURL(u) ||
		tidal.IsStreamURL(u) ||
		audiobookshelf.IsStreamURL(u) ||
		lyrion.IsStreamURL(u) ||
		yandex.IsStreamURL(u)
}

func restoreJellyfinContext(state resume.State, prov *jellyfin.Provider) ([]playlist.Track, int, string, bool) {
	if prov == nil || len(state.Context) == 0 {
		return nil, 0, "", false
	}
	index := state.ContextIndex
	if index < 0 || index >= len(state.Context) || state.Context[index].Path != state.Path {
		index = -1
		for i, track := range state.Context {
			if track.Path == state.Path {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return nil, 0, "", false
	}
	if _, ok := prov.RestoreTrack(state.Context[index]); !ok {
		return nil, 0, "", false
	}

	tracks := append([]playlist.Track(nil), state.Context...)
	for i, track := range tracks {
		if restored, ok := prov.RestoreTrack(track); ok {
			tracks[i] = restored
		}
	}
	return tracks, index, tracks[index].Path, true
}

func run(overrides config.Overrides, positional []string, daemon, visualizer60FPS bool, sound soundStart) error {
	// ddsonic: no player without a usable IPC socket or with a config.toml
	// that cannot be read as written (configcheck_ddsonic.go).
	if err := startupChecks(); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	savedAutoPlay := cfg.AutoPlay // ddsonic: Settings → Auto Play shows config.toml's, not a flag's
	overrides.Apply(&cfg)
	retiredStart := hideProviders(&cfg) // ddsonic: only 1.0's providers (providers_ddsonic.go)
	// ddsonic: the plain-HTTP NetEase lyrics only when asked for (#136).
	lyrics.SetNetEaseFallback(cfg.Ddsonic.NetEaseLyrics)

	closeLog, appliedLevel, logErr := initLogging(cfg.LogLevel)
	defer closeLog()
	if logErr != nil {
		fmt.Fprintf(os.Stderr, "logging: %v (continuing without file log)\n", logErr)
		applog.Status("logging: %v", logErr)
	} else {
		applog.Info("%s starting (version=%s level=%s)", appmeta.ClientName(), appmeta.Version(), appliedLevel) // ddsonic
	}
	retiredYouTubeNotice(cfg.Ddsonic.RetiredYouTube) // ddsonic (providers_ddsonic.go)

	// Public providers are always available; account providers register when configured.
	radioFavorites := radio.LoadFavorites()
	radioProv := radio.New(radio.Options{
		Favorites: radioFavorites,
		Country:   cfg.Radio.Country,
	})
	localProv := local.New()

	var providers []model.ProviderEntry
	// The cliamp radio channels come first: they are the view cliamp opens on.
	providers = append(providers, model.ProviderEntry{Key: "cliamp", Name: "cliamp radio", Provider: radio.NewChannels()})
	providers = append(providers, model.ProviderEntry{Key: "radio", Name: "Radio", Provider: radioProv})
	if localProv != nil {
		providers = append(providers, model.ProviderEntry{Key: "local", Name: "Local", Provider: localProv})
	}
	podcastProv := podcast.New(cfg.Podcast.Country)
	// Flush per-episode listening state that the throttled writer still holds.
	defer podcastProv.Close()
	providers = append(providers, model.ProviderEntry{Key: "podcast", Name: "Podcasts", Provider: podcastProv})

	// ddsonic: config.toml only, which hideProviders blanks. NAVIDROME_* and
	// LYRION_* no longer build a client (#302): the Lyrion one kept its
	// lyrion:// resolver registered below (retiredenv_ddsonic_test.go).
	var navClient *navidrome.NavidromeClient
	if c := navidrome.NewFromConfig(cfg.Navidrome); c != nil {
		navClient = c
	}
	if navClient != nil {
		providers = append(providers, model.ProviderEntry{Key: "navidrome", Name: "Navidrome", Provider: navClient})
	}

	var lyrionClient *lyrion.Client
	if c := lyrion.NewFromConfig(cfg.Lyrion); c != nil {
		lyrionClient = c
	}
	if lyrionClient != nil {
		providers = append(providers, model.ProviderEntry{Key: "lyrion", Name: "Lyrion", Provider: lyrionClient})
	}

	if plexProv := plex.NewFromConfig(cfg.Plex); plexProv != nil {
		providers = append(providers, model.ProviderEntry{Key: "plex", Name: "Plex", Provider: plexProv})
	}

	var jellyProv *jellyfin.Provider
	if p := jellyfin.NewFromConfig(cfg.Jellyfin); p != nil {
		jellyProv = p
		providers = append(providers, model.ProviderEntry{Key: "jellyfin", Name: "Jellyfin", Provider: jellyProv})
	}

	if embyProv := emby.NewFromConfig(cfg.Emby); embyProv != nil {
		providers = append(providers, model.ProviderEntry{Key: "emby", Name: "Emby", Provider: embyProv})
	}

	if absProv := audiobookshelf.NewFromConfig(cfg.Audiobookshelf); absProv != nil {
		providers = append(providers, model.ProviderEntry{Key: "audiobookshelf", Name: "Audiobookshelf", Provider: absProv})
	}

	var spotifyProv *spotify.SpotifyProvider
	if cfg.Spotify.IsSet() {
		clientID := cfg.Spotify.ResolveClientID(spotify.DefaultClientID)
		spotifyProv = spotify.New(nil, clientID, cfg.Spotify.Bitrate)
		providers = append(providers, model.ProviderEntry{Key: "spotify", Name: "Spotify", Provider: spotifyProv})
	}

	var qobuzProv *qobuz.QobuzProvider
	if cfg.Qobuz.IsSet() {
		qobuzProv = qobuz.New(cfg.Qobuz.Quality)
		providers = append(providers, model.ProviderEntry{Key: "qobuz", Name: "Qobuz", Provider: qobuzProv})
	}

	var tidalProv *tidal.TidalProvider
	if cfg.Tidal.IsSet() {
		tidalProv = tidal.New(cfg.Tidal.Quality, cfg.Tidal.ClientID, cfg.Tidal.ClientSecret)
		providers = append(providers, model.ProviderEntry{Key: "tidal", Name: "Tidal", Provider: tidalProv})
	}

	yaProv := yandex.NewFromConfig(yandex.Config{
		Enabled: cfg.Yandex.Enabled,
		Token:   cfg.Yandex.Token,
	})
	if yaProv != nil {
		providers = append(providers, model.ProviderEntry{Key: "yandex", Name: "Yandex Music", Provider: yaProv})
	}

	if spotifyProv != nil {
		defer spotifyProv.Close()
	}
	if qobuzProv != nil {
		defer qobuzProv.Close()
	}
	if tidalProv != nil {
		defer tidalProv.Close()
	}

	// ddsonic: "search" searched YouTube, and "search-sc" SoundCloud through
	// yt-dlp; both were retired (retiredSearch, providers_ddsonic.go).
	if err := retiredSearch(positional); err != nil {
		return err
	}

	resolved, err := resolve.Args(positional)
	if err != nil {
		return err
	}

	defaultProvider := cfg.Provider
	if defaultProvider == "" {
		defaultProvider = "cliamp"
	}
	defaultRadio := len(positional) == 0 && !sound.chosen() && defaultProvider == "radio" // ddsonic: a --sound is chosen too (#274)
	// The cliamp radio view waits for the listener to pick a channel. The
	// daemon has no view, and auto-play expects sound without a keypress, so
	// both start with the live channel streams instead.
	// ddsonic: not when config.toml's start provider was YouTube's, retired:
	// the channels would play in its place.
	// ddsonic: nor while Radio is off (#318, main_sources_ddsonic.go).
	defaultRadio = defaultRadio && cfg.SourceEnabled(config.SourceRadio)
	liveChannels := len(positional) == 0 && !sound.chosen() && startsLiveChannels(cfg, defaultProvider, daemon, retiredStart) // ddsonic: #274
	resumeState := resume.Load()

	pl := playlist.New()
	if sound.chosen() {
		// ddsonic: --sound (#274) is the start queue, as its list, from the
		// sound chosen. --sound beside --playlist is refused before this
		// (chosenSound, sounds_ddsonic.go).
		cfg.Playlist = ""
		pl.Add(sound.tracks...)
		pl.SetIndex(sound.index)
	} else if cfg.Playlist != "" && localProv != nil {
		tracks, err := localProv.Tracks(cfg.Playlist)
		if err != nil {
			return fmt.Errorf("playlist %q: %w", cfg.Playlist, err)
		}
		pl.Add(tracks...)
	} else if liveChannels {
		// The channel list lives in the M3U the radio provider already serves,
		// so resolve that instead of restating it here: the startup playlist
		// then matches what browsing "cliamp radio" shows -- same channels,
		// same order, same titles -- and a new channel needs no code change.
		// It goes through the normal pending path, so the fetch happens in the
		// background rather than delaying launch.
		resolved.Pending = append(resolved.Pending, radio.BuiltinURL) // ddsonic: in the M3U's order; the library lists the channels A–Z
	}
	pl.Add(resolved.Tracks...)
	// ddsonic: arguments that give nothing to play, with nothing else in
	// the start queue (--playlist's tracks), say so in place of an empty
	// player (cli_paths_ddsonic.go, #274).
	if err := nothingToPlay(positional, resolved, pl.Len()); err != nil {
		return err
	}

	restoredJellyfinChoice := false
	restoredJellyfinIndex := 0
	restoredResumePath := ""
	if !daemon && defaultProvider == "jellyfin" && jellyProv != nil && cfg.Playlist == "" && len(positional) == 0 && len(resolved.Pending) == 0 && pl.Len() == 0 {
		if tracks, index, activePath, ok := restoreJellyfinContext(resumeState, jellyProv); ok {
			pl.Add(tracks...)
			restoredJellyfinChoice = true
			restoredJellyfinIndex = index
			restoredResumePath = activePath
		}
	}

	// Daemon mode has no UI loop to drain pending URLs (feeds, M3U, PLS),
	// so resolve them synchronously here. The TUI path does this in the
	// background via m.SetPendingURLs.
	if daemon && len(resolved.Pending) > 0 {
		fmt.Fprintf(os.Stderr, "cliamp: resolving %d remote URL(s)...\n", len(resolved.Pending))
		remote, err := resolve.Remote(resolved.Pending)
		if err != nil {
			return fmt.Errorf("resolve remote: %w", err)
		}
		pl.Add(remote...)
	}

	if cfg.AudioDevice != "" {
		cleanup := player.PrepareAudioDevice(cfg.AudioDevice)
		defer cleanup()
	}

	sampleRate := cfg.SampleRate
	if sampleRate == 0 {
		if detected := player.DeviceSampleRate(); detected > 0 {
			sampleRate = detected
		} else {
			sampleRate = 44100
		}
	}

	p, err := player.New(player.Quality{
		SampleRate:      sampleRate,
		BufferMs:        cfg.BufferMs,
		ResampleQuality: cfg.ResampleQuality,
		BitDepth:        cfg.BitDepth,
	})
	if err != nil {
		return fmt.Errorf("player: %w", err)
	}
	defer p.Close()
	p.SetNormalization(playerNormalization(cfg.Ddsonic.VolumeNormalization)) // ddsonic: main_normalization_ddsonic.go

	if spotifyProv != nil {
		p.RegisterStreamerFactory("spotify:", spotifyProv.PlaybackStreamer) // ddsonic: decoded away from the speaker
	}
	p.RegisterStreamerFactory(noise.Scheme, noise.Factory(sampleRate)) // ddsonic: Sounds → Generated Noise (#47)
	// ddsonic: Sounds → Ambient Sounds (#47), downloaded on first play
	p.RegisterLoadingStreamerFactory(ambient.Scheme, ambient.Factory(ambientStore(), ambient.Recordings))

	if yaProv != nil {
		// Yandex tracks carry yandex:track: URIs; the provider resolves them
		// to a fresh signed stream URL when playback starts.
		p.RegisterSourceResolver(yandex.TrackURIPrefix, func(uri string) (player.ResolvedSource, error) {
			u, err := yaProv.ResolveSource(uri)
			if err != nil {
				return player.ResolvedSource{}, fmt.Errorf("resolve Yandex source: %w", err)
			}
			return player.ResolvedSource{URL: u}, nil
		})
	}

	if tidalProv != nil {
		// Tidal tracks carry tidal:// URIs; the provider resolves them to a
		// fresh signed URL or DASH segment list when playback starts.
		p.RegisterSourceResolver(tidal.TrackURIPrefix, func(uri string) (player.ResolvedSource, error) {
			u, segments, err := tidalProv.ResolveSource(uri)
			return player.ResolvedSource{URL: u, Segments: segments}, err
		})
	}

	if lyrionClient != nil {
		p.RegisterSourceResolver(lyrion.TrackURIPrefix, func(uri string) (player.ResolvedSource, error) {
			u, segments, err := lyrionClient.ResolveSource(uri)
			return player.ResolvedSource{URL: u, Segments: segments}, err
		})
	}

	if jellyProv != nil {
		// Refresh restored Jellyfin URLs without changing logical playlist paths.
		for _, scheme := range []string{"http://", "https://"} {
			p.RegisterSourceResolver(scheme, func(rawURL string) (player.ResolvedSource, error) {
				u, err := jellyProv.ResolveSource(rawURL)
				return player.ResolvedSource{URL: u}, err
			})
		}
	}

	p.RegisterBufferedURLMatcher(isBufferedProviderURL)

	// Pull now-playing for stations that carry no inline ICY metadata (NTS, FIP).
	p.RegisterStreamMetadataResolver(radiometa.Resolver)

	cfg.ApplyPlayer(p)
	cfg.ApplyPlaylist(pl)
	ui.SetPadding(cfg.PaddingH, cfg.PaddingV)

	if daemon {
		if cfg.EQPreset != "" && cfg.EQPreset != "Custom" {
			if preset, ok := model.EQPresetByName(cfg.EQPreset); ok {
				for i, gain := range preset.Bands {
					p.SetEQBand(i, gain)
				}
			}
		}
		return runDaemon(p, pl, localProv, enabledProviders(providers, cfg), cfg.AutoPlay, cfg.EQPreset) // ddsonic: #318
	}

	themes := theme.LoadAll()

	pluginBroker := ipc.NewBroker()
	defer pluginBroker.Close()

	providers = supportedOnly(providers)         // ddsonic: providers_ddsonic.go
	providers = enabledProviders(providers, cfg) // ddsonic: #318, main_sources_ddsonic.go
	m := model.New(p, pl, providers, defaultProvider, localProv, themes, config.SaveFunc{})
	m.SetRadioFavorites(radioFavorites)
	if defaultProvider == "jellyfin" && jellyProv != nil {
		m.SetResumeSaver(func(track playlist.Track, positionSec int, context []playlist.Track, contextIndex int) {
			if _, ok := jellyProv.RestoreTrack(track); !ok {
				return
			}
			resume.SaveState(resume.State{
				Path: track.Path, PositionSec: positionSec,
				Context: context, ContextIndex: contextIndex,
			})
		})
	}
	if restoredJellyfinChoice {
		m.SetInitialTrack(restoredJellyfinIndex)
	}
	if sound.chosen() {
		m.SetInitialTrack(sound.index) // ddsonic: --sound (#274)
	}
	m.SetIPCBroker(pluginBroker)
	m.SetCustomEQBands(cfg.EQ)
	m.SetVisVolumeLinked(cfg.VisVolumeLinked)
	m.SetSleepFade(cfg.Ddsonic.SleepFade)       // ddsonic: the sleep timer
	m.SetSleepPresets(cfg.Ddsonic.SleepPresets) // ddsonic: its presets (#204)
	if overrides.Sleep != nil {
		m.StartSleepTimer(*overrides.Sleep) // ddsonic: --sleep (sleep_cli_ddsonic.go)
	}
	m.SetVisRows(cfg.VisRows)
	m.SetVisualizer60FPS(visualizer60FPS)

	m.SetSeekStepLarge(cfg.SeekStepLargeDuration())
	m.SetLyricsOffset(cfg.LyricsOffsetMs)
	m.SetInitialDirectory(cfg.InitialDirectory)
	m.SetPendingURLs(resolved.Pending)
	m.SetAudioDevice(startAudioDevice(cfg.AudioDevice, player.SystemManagedOutput())) // ddsonic: what "ddsonic device" reports (ui/model/device_ddsonic.go, main_device_ddsonic.go)
	if cfg.Playlist != "" && len(resolved.Tracks) == 0 && len(resolved.Pending) == 0 {
		m.SetLoadedPlaylist(cfg.Playlist)
	}
	if len(resolved.Tracks) == 0 && len(resolved.Pending) == 0 && pl.Len() == 0 {
		m.StartInProvider()
	}
	// ddsonic: the library navigation is the main screen, backed by the
	// synced catalog when one is available.
	cat := openCatalog(spotifyProv, radioProv, cfg)
	defer cat.close()
	src := librarySources(providers, cfg.InitialDirectory, cat) // ddsonic: #135
	src.ChannelFavorites = channelFavorites(&m)                 // ddsonic: #135
	src.LocalFavorites = localFavorites(&m, cat)                // ddsonic: #324
	src.RadioDirectory = cat.radioDirectory()                   // ddsonic: #297, the runtime's store
	// ddsonic: Radio → Recently Played, kept in the config directory only.
	src.RecentlyPlayed = m.SetRecentStations(radio.LoadRecentStations())
	src.Pins = libraryPins(cfg.Ddsonic.LibraryPins) // ddsonic: #319
	src = enabledSources(src, cfg)                  // ddsonic: #318, main_sources_ddsonic.go
	m.SetLibrary(library.Root(src))
	m.SetLibraryPins(src.Pins, saveLibraryPins)
	m.SetFrameBorder(cfg.Ddsonic.Border)
	// ddsonic: Settings → Border applies at once and saves the root border;
	// Settings → Auto Play saves the root auto_play for the next launch
	// only (ui/model/library_settings.go).
	m.SetBorderSetting(config.SaveBorder)
	m.SetAutoPlaySetting(savedAutoPlay, config.SaveAutoPlay)
	setSourceSettings(&m, cfg, config.SaveSourceEnabled) // ddsonic: #318, next launch (main_sources_ddsonic.go)
	// ddsonic: Settings → Music Sources → Radio → Automatic Refresh saves
	// [radio] directory_refresh and moves the running directory schedule
	// to it, sending nothing; its Refresh Now is the catalog runtime's
	// refresh (cat.configure).
	m.SetRadioRefreshSetting(cfg.Ddsonic.RadioDirectoryRefresh, cat.radioRefreshSaver(config.SaveRadioDirectoryRefresh))
	setRadioHomeCountry(&m, radioProv, cfg.Radio.Country, config.SaveRadioCountry) // ddsonic: main_home_country_ddsonic.go
	// ddsonic: artwork as configured, changed in Settings and saved to
	// the root artwork alone (main_ddsonic.go, ui/model/library_settings.go)
	m.SetArtworkSetting(cfg.Ddsonic.Artwork, artworkLoader(true), config.SaveArtwork)
	m.SetStationFavicons(cat.stationFavicons()) // ddsonic: Track Info's station favicon (main_radio_artwork_ddsonic.go)
	// ddsonic: metadata_enrichment is off by default and routes nothing
	// anywhere; on, Track Info looks the playing track up on MusicBrainz
	// (main_metadata_ddsonic.go). Settings turns it on, after asking, and
	// off, saved to that line alone (ui/model/library_settings_metadata_ddsonic.go).
	m.SetMetadataEnrichment(cfg.Ddsonic.MetadataEnrichment)
	m.SetMetadataSetting(config.SaveMetadataEnrichment)
	lookupSend := &programSend{}
	if err := wireMetadataLookup(&m, lookupSend.send, nil); err != nil {
		applog.Warn("metadata lookup unavailable: %v", err)
	}
	defer m.CloseMetadataLookup() // ddsonic: after the program ends: cancels and waits, bounded
	cat.configure(&m)
	// ddsonic: Settings → Music Sources → Spotify → Automatic Refresh saves
	// [spotify] refresh, only into a [spotify] already there; Manual only
	// applies at once, an interval at the next launch, and neither sends
	// anything (main_settings_spotify_ddsonic.go). Its Refresh Now is the
	// catalog runtime's refresh, as r is.
	m.SetSpotifyRefreshSetting(cfg.Ddsonic.SpotifyRefresh, cat.spotifyRefreshSaver(config.SaveSpotifyRefresh))
	// ddsonic: Settings → Playback → Volume Normalization saves the root
	// volume_normalization and hands the mode to the player for the next
	// track (main_normalization_ddsonic.go).
	m.SetNormalizationSetting(cfg.Ddsonic.VolumeNormalization, normalizationSaver(p, config.SaveVolumeNormalization))
	// ddsonic: Settings → Sorting → Albums saves the root album_sort, the
	// order Albums lists open in from then on (main_sorting_ddsonic.go).
	m.SetAlbumSortSetting(albumSort(cfg.Ddsonic.AlbumSort), albumSortSaver(config.SaveAlbumSort))
	if spotifyProv != nil {
		librarySignIn(&m, spotifyProv) // ddsonic: main_ddsonic.go
	}
	if cfg.EQPreset != "" && cfg.EQPreset != "Custom" {
		m.SetEQPreset(cfg.EQPreset, nil)
	}
	// ddsonic: applied, not saved (quitting does not save it either), so a
	// --start-theme override or a theme = "$NAME" stays what config.toml
	// holds, and so does a configured theme that cannot be found.
	if cfg.Theme != "" && !m.SetTheme(cfg.Theme) {
		applog.Info("theme %q is not available; using the default", cfg.Theme)
	}
	if cfg.Visualizer != "" && !m.SetVisualizer(cfg.Visualizer) {
		// ddsonic: say so. A config may name a mode ddsonic does not offer (Logo).
		applog.Info("visualizer %q is not available in %s; using the default", cfg.Visualizer, appmeta.ClientName())
	}
	if cfg.AutoPlay && !restoredJellyfinChoice {
		m.SetAutoPlay(true)
	}
	if cfg.LowPower {
		m.SetLowPower(true)
	}
	if cfg.Simplified {
		m.SetSimplified(true)
	}
	// ddsonic (#50): key_hints, else the legacy hide_help_bar; the help-bar
	// flags decide over both for one launch.
	m.SetKeyHints(cfg.KeyHints())
	if cfg.HideSettingsPane {
		m.SetHideSettingsPane(true)
	}
	if cfg.ShowMetadata {
		m.SetShowMetadata(true)
	}
	if cfg.Expanded {
		m.SetExpanded(true)
	}

	if resumeState.Path != "" && resumeState.PositionSec > 0 {
		// Jellyfin resumes the restored context above; preserve cliamp's
		// existing positional-file behavior for other providers.
		switch {
		case restoredResumePath != "":
			m.SetResume(restoredResumePath, resumeState.PositionSec)
		case !defaultRadio && len(positional) > 0:
			m.SetResume(resumeState.Path, resumeState.PositionSec)
		}
	}

	progOpts := []tea.ProgramOption{tea.WithFPS(defaultUIFPS)}
	if cfg.LowPower {
		progOpts[0] = tea.WithFPS(lowPowerUIFPS)
	}
	prog := tea.NewProgram(m, progOpts...)
	lookupSend.p.Store(prog) // ddsonic: the metadata lookup's answers reach this program

	if spotifyProv != nil {
		spotify.SetAuthURLObserver(func(u string) {
			prog.Send(model.ProvAuthURLMsg{ProviderName: spotifyProv.Name(), URL: u})
		})
		defer spotify.SetAuthURLObserver(nil)
	}
	if qobuzProv != nil {
		qobuz.SetAuthURLObserver(func(u string) {
			prog.Send(model.ProvAuthURLMsg{ProviderName: qobuzProv.Name(), URL: u})
		})
		defer qobuz.SetAuthURLObserver(nil)
	}
	if tidalProv != nil {
		tidal.SetAuthURLObserver(func(u string) {
			prog.Send(model.ProvAuthURLMsg{ProviderName: tidalProv.Name(), URL: u})
		})
		defer tidal.SetAuthURLObserver(nil)
	}

	svc, svcErr := wireMediaCtl(prog)
	if svcErr != nil {
		applog.Warn("media control (MPRIS/NowPlaying) unavailable: %v", svcErr)
	} else if svc != nil {
		defer svc.Close()
	}

	ipcSrv, ipcErr := ipc.NewServerWithBroker(ipc.DefaultSocketPath(), pluginBroker)
	if ipcErr != nil {
		fmt.Fprintf(os.Stderr, "ipc: %v\n", ipcErr)
	} else {
		defer ipcSrv.Close()
		ipcSrv.SetV2Dispatcher(newTUIV2Dispatcher(prog, ipcSrv.JobStore()))
		ipcSrv.SetOperationRegistry(ddsonicOperations()) // ddsonic: no mono operation
		go publishV2JobEvents(ipcSrv.Done(), ipcSrv.JobStore(), pluginBroker)
	}

	cat.start(prog) // ddsonic: background catalog sync, once the program is about to run
	finalModel, err := mediactl.Run(prog, svc)
	m.StopLibrary()                           // ddsonic: however the program ended (a signal skips Update)
	if seq := m.ArtworkCleanup(); seq != "" { // ddsonic: an image a signal left behind
		_, _ = os.Stdout.WriteString(seq)
	}
	if err != nil {
		return err
	}

	if fm, ok := finalModel.(model.Model); ok {
		saveOnQuit(fm, defaultProvider)
	}

	return nil
}

// quitState is what the player quit with that is kept for the next start.
type quitState interface {
	ResumeState() (path string, secs int, playlist string)
	ResumeContext() ([]playlist.Track, int)
}

// saveOnQuit keeps the resume point once the player has quit.
// ddsonic: it does not save the theme. A theme is saved when it is chosen
// (the picker, or the theme operation over IPC). The theme showing at quit
// may be a --start-theme override, an expanded theme = "$NAME", a preview,
// or Default standing in for a configured theme that could not be found;
// writing it would replace what config.toml holds.
func saveOnQuit(fm quitState, defaultProvider string) {
	if path, secs, playlistName := fm.ResumeState(); path != "" && secs > 0 {
		if defaultProvider == "jellyfin" && jellyfin.IsStreamURL(path) {
			context, index := fm.ResumeContext()
			resume.SaveState(resume.State{
				Path: path, PositionSec: secs, Playlist: playlistName,
				Context: context, ContextIndex: index,
			})
		} else {
			resume.Save(path, secs, playlistName)
		}
	}
}

func newTUIV2Dispatcher(prog *tea.Program, jobs *ipc.JobStore) ipc.V2Dispatcher {
	return ipc.V2DispatcherFunc(func(ctx context.Context, request ipc.V2Request) (ipc.V2Result, *ipc.V2Error) {
		if request.Operation == "runtime.snapshot" || request.Operation == "runtime.status" {
			request.Method = "state.get"
			request.Operation = ""
		}
		switch request.Method {
		case "state.get", "spectrum.get":
			reply := make(chan model.V2RequestResult, 1)
			go prog.Send(model.V2RequestMsg{Request: request, Reply: reply})
			select {
			case result := <-reply:
				return result.Result, result.Error
			case <-ctx.Done():
				return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeCanceled, Message: ipc.V2MessageCanceled}
			case <-time.After(3 * time.Second):
				return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeUnavailable, Message: ipc.V2MessageUnavailable}
			}
		}

		job, err := jobs.CreateWithContext(ctx, request.Operation)
		if err != nil {
			return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeConflict, Message: ipc.V2MessageConflict}
		}
		// Program.Send may wait for the TUI update loop. Job submission itself
		// stays non-blocking so the IPC response can always acknowledge the job.
		go prog.Send(model.V2RequestMsg{Request: request, Jobs: jobs, JobID: job.ID})
		return ipc.V2Result{Job: &job}, nil
	})
}

func publishV2JobEvents(done <-chan struct{}, jobs *ipc.JobStore, broker *ipc.Broker) {
	for {
		select {
		case <-done:
			return
		case event := <-jobs.Events():
			data, err := json.Marshal(event)
			if err == nil {
				_ = broker.Publish("runtime.job", data, false)
			}
		}
	}
}

// initLogging always returns a non-nil close func so the caller can defer
// it unconditionally, plus the applied level as a string for diagnostics.
// Errors come back as the third return value; the close func is a no-op
// and the level string is empty in that case.
func initLogging(levelStr string) (func() error, string, error) {
	noop := func() error { return nil }
	level, err := applog.ParseLevel(levelStr)
	if err != nil {
		return noop, "", err
	}
	dir, err := appdir.Dir()
	if err != nil {
		return noop, "", fmt.Errorf("resolve config dir: %w", err)
	}
	closeFn, err := applog.Init(filepath.Join(dir, appdir.Name+".log"), level) // ddsonic: ddsonic.log
	if err != nil {
		return noop, "", err
	}
	return closeFn, level.String(), nil
}

func wireMediaCtl(prog *tea.Program) (*mediactl.Service, error) {
	svc, err := mediactl.New(prog.Send)
	if err != nil || svc == nil {
		return svc, err
	}
	go prog.Send(model.AttachNotifier(svc))
	return svc, nil
}

// userIPCError renders ipc.ErrNotRunning as the wording users see. The ipc
// package returns a bare sentinel, so all CLI copy stays in the command layer.
func userIPCError(err error) error {
	if errors.Is(err, ipc.ErrNotRunning) {
		return fmt.Errorf("%s is not running (no socket at %s)", appmeta.ClientName(), ipc.DefaultSocketPath()) // ddsonic
	}
	return socketPathAdvice(err) // ddsonic: sockpath_ddsonic.go
}

func ipcSend(operation string, params ipc.Request) (ipc.Response, error) {
	return ipcSendWithContext(context.Background(), operation, params)
}

func ipcSendWithContext(ctx context.Context, operation string, params ipc.Request) (ipc.Response, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return ipc.Response{}, fmt.Errorf("marshal %s parameters: %w", operation, err)
	}
	return ipcSendRaw(ctx, operation, raw)
}

// ipcSendRaw is ipcSendWithContext with the parameters already encoded.
func ipcSendRaw(ctx context.Context, operation string, raw json.RawMessage) (ipc.Response, error) {
	response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{
		ID:        json.RawMessage(`"cliamp"`),
		Method:    "operation.submit",
		Operation: operation,
		Params:    raw,
	})
	if err != nil {
		return ipc.Response{}, userIPCError(err)
	}
	if err := v2ResponseError(response); err != nil {
		return ipc.Response{}, err
	}
	if response.Job == nil {
		return ipc.Response{}, fmt.Errorf("%s returned no job", operation)
	}
	response, err = waitForV2Job(ctx, response.Job.ID)
	if err != nil {
		return ipc.Response{}, err
	}
	if response.Job == nil {
		return ipc.Response{}, fmt.Errorf("%s completed without a job", operation)
	}
	var result ipc.Response
	if err := json.Unmarshal(response.Job.Result, &result); err != nil {
		return ipc.Response{}, fmt.Errorf("decode %s result: %w", operation, err)
	}
	if !result.OK {
		return result, fmt.Errorf("%s", result.Error)
	}
	return result, nil
}

func ipcState() (ipc.RuntimeSnapshot, error) {
	response, err := ipc.SendV2(ipc.DefaultSocketPath(), ipc.V2Request{ID: json.RawMessage(`"cliamp"`), Method: "state.get"})
	if err != nil {
		return ipc.RuntimeSnapshot{}, userIPCError(err)
	}
	if err := v2ResponseError(response); err != nil {
		return ipc.RuntimeSnapshot{}, err
	}
	if response.Snapshot == nil {
		return ipc.RuntimeSnapshot{}, fmt.Errorf("state response has no snapshot")
	}
	return *response.Snapshot, nil
}

func stateResult(snapshot ipc.RuntimeSnapshot) ipc.Response {
	return ipc.Response{
		OK:         true,
		State:      snapshot.State,
		Track:      snapshot.Track,
		Position:   snapshot.Position,
		Duration:   snapshot.Duration,
		Volume:     snapshot.Volume,
		Playlist:   snapshot.Playlist,
		Index:      snapshot.Index,
		Total:      snapshot.Total,
		Visualizer: snapshot.Visualizer,
		Shuffle:    snapshot.Shuffle,
		Repeat:     snapshot.Repeat,
		Mono:       snapshot.Mono,
		Speed:      snapshot.Speed,
		EQPreset:   snapshot.EQPreset,
		Theme:      snapshot.Theme,
		EQBands:    snapshot.EQBands,
	}
}

func main() {
	appmeta.SetVersion(version)
	// ddsonic: the 1.0 surface (cli_ddsonic.go), with "--" before paths
	// (cli_paths_ddsonic.go)
	if err := runCLI(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, cliError(err)) // ddsonic
		os.Exit(1)
	}
}
