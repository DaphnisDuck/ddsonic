package main

// ddsonic (#330, Golden Ears F5): --bit-depth sets FFmpeg's transport for one
// session only when it is given; without it, config.toml's value stands.

import "testing"

func TestBitDepthOption(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want int // 0: no override
	}{
		{[]string{"x.m4a"}, 0},
		{[]string{"--bit-depth", "16", "x.m4a"}, 16},
		{[]string{"--bit-depth=32"}, 32},
		{[]string{"--bit-depth", "24"}, 24}, // config.Overrides.Apply takes the nearest depth
	} {
		ov, _, err := startOverrides(t, tt.args...)
		if err != nil {
			t.Fatalf("%q: %v", tt.args, err)
		}
		got := 0
		if ov.BitDepth != nil {
			got = *ov.BitDepth
		}
		if got != tt.want {
			t.Errorf("%q: BitDepth override = %d, want %d", tt.args, got, tt.want)
		}
	}
}
