package main

import (
	"os"
	"runtime/debug"

	"github.com/oxio/kvf/v2/cmd"
)

// version is set via ldflags during build: -X main.version=<version>
var version = "dev"

func init() {
	// If version wasn't set via ldflags, try to get it from build info.
	// This allows `go install` users to see a meaningful version.
	if info, ok := debug.ReadBuildInfo(); ok {
		version = resolveVersion(version, info)
	}
}

func resolveVersion(current string, info *debug.BuildInfo) string {
	if current != "dev" || info == nil {
		return current
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" && setting.Value != "" {
			if len(setting.Value) >= 7 {
				return setting.Value[:7] // short commit hash
			}
			return setting.Value
		}
	}
	return current
}

func main() {
	cmd.SetVersion(version)
	cmd.SetOut(os.Stdout)
	cmd.Execute()
}
