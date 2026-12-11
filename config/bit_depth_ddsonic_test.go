package config

// ddsonic (#330, Golden Ears F5): bit_depth is FFmpeg's decoded-audio
// transport. Only an absent setting takes the 32 (f32le) default; an explicit
// value keeps its nearest supported depth, and the file is never rewritten.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadBitDepth(t *testing.T) {
	tests := []struct {
		name string
		file string // config.toml contents; "" means no file at all
		want int
	}{
		{"no config file", "", 32},
		{"setting absent", "volume = -3\n", 32},
		{"explicit 16", "bit_depth = 16\n", 16},
		{"explicit 32", "bit_depth = 32\n", 32},
		{"explicit 24 takes the nearest depth", "bit_depth = 24\n", 32},
		{"explicit 8 takes the nearest depth", "bit_depth = 8\n", 16},
		{"explicit 0 takes the nearest depth", "bit_depth = 0\n", 16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			path := filepath.Join(os.Getenv("HOME"), ".config", "ddsonic", "config.toml")
			if tt.file != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tt.file), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.BitDepth != tt.want {
				t.Errorf("BitDepth = %d, want %d", cfg.BitDepth, tt.want)
			}

			if tt.file == "" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("Load() created %s (stat error %v)", path, err)
				}
				return
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.file {
				t.Errorf("Load() rewrote config.toml: %q, want %q", got, tt.file)
			}
		})
	}
}

func TestOverridesApplyBitDepth(t *testing.T) {
	depth := func(v int) *int { return &v }
	tests := []struct {
		name     string
		loaded   int
		override *int
		want     int
	}{
		{"no flag keeps the default", 32, nil, 32},
		{"no flag keeps an explicit 16", 16, nil, 16},
		{"flag 16 over the default", 32, depth(16), 16},
		{"flag 32 over an explicit 16", 16, depth(32), 32},
		{"flag 24 takes the nearest depth", 16, depth(24), 32},
		{"flag 0 takes the nearest depth", 32, depth(0), 16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaultConfig()
			cfg.BitDepth = tt.loaded
			Overrides{BitDepth: tt.override}.Apply(&cfg)
			if cfg.BitDepth != tt.want {
				t.Errorf("BitDepth = %d, want %d", cfg.BitDepth, tt.want)
			}
		})
	}
}
