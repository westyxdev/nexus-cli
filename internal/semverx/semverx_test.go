package semverx_test

import (
	"testing"

	"github.com/westyxdev/nexus-cli/internal/semverx"
)

func TestIsKnown(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"dev", false},
		{"garbage", false},
		{"", false},
		{"0.6.0", true},
		{"v0.6.0", true},
		{"0.6.0-beta.1", true},
		{"v0.6.0-beta.1", true},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := semverx.IsKnown(tt.input)
			if got != tt.want {
				t.Errorf("IsKnown(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"0.6.0", "v0.6.0"},
		{"v0.6.0", "v0.6.0"},
		{"0.6.0-beta.1", "v0.6.0-beta.1"},
		{"dev", ""},
		{"garbage", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := semverx.Normalize(tt.input)
			if got != tt.want {
				t.Errorf("Normalize(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"0.6.0-beta.1", "0.6.0", -1},
		{"0.6.0", "0.6.0-beta.1", 1},
		{"0.6.0", "0.6.1", -1},
		{"0.6.1", "0.6.0", 1},
		{"0.6.0", "0.6.0", 0},
		{"v0.6.0", "0.6.0", 0},
	}
	for _, tt := range tests {
		t.Run(tt.a+"_vs_"+tt.b, func(t *testing.T) {
			got := semverx.Compare(tt.a, tt.b)
			if got != tt.want {
				t.Errorf("Compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}
