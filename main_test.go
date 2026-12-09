package main

import (
	"runtime/debug"
	"testing"
)

func TestResolveVersion(t *testing.T) {
	tests := []struct {
		name    string
		current string
		info    *debug.BuildInfo
		want    string
	}{
		{
			name:    "ldflags version takes precedence",
			current: "v2.1.0",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v2.0.0"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abcdef1234567890"},
				},
			},
			want: "v2.1.0",
		},
		{
			name:    "module version from go install",
			current: "dev",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v2.1.0"},
			},
			want: "v2.1.0",
		},
		{
			name:    "devel module falls back to short vcs revision",
			current: "dev",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "(devel)"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "a0e41a4123456789"},
				},
			},
			want: "a0e41a4",
		},
		{
			name:    "short vcs revision preserved as-is",
			current: "dev",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "(devel)"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abc12"},
				},
			},
			want: "abc12",
		},
		{
			name:    "no build info keeps dev",
			current: "dev",
			info:    nil,
			want:    "dev",
		},
		{
			name:    "empty module version and no vcs keeps dev",
			current: "dev",
			info:    &debug.BuildInfo{},
			want:    "dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveVersion(tt.current, tt.info); got != tt.want {
				t.Errorf("resolveVersion(%q, ...) = %q, want %q", tt.current, got, tt.want)
			}
		})
	}
}
