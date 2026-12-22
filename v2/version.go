// Package picman holds what the whole app shares: its version.
package picman

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var versionFile string

// Version is the app's version. VERSION is the one place to change it: the
// build script, the window, the settings page and the update check read it.
var Version = strings.TrimSpace(versionFile)

// Build (the number of commits) and Commit (short hash, "-dirty" when built
// from uncommitted changes) are set by scripts/build-macos-app.sh with
// -ldflags -X; `go run` leaves them empty.
var (
	Build  = ""
	Commit = ""
)

// BuildLabel describes the build for the about page, such as
// "2.1.0 (312 · f66a4e8)", or just the version for a development run.
func BuildLabel() string {
	if Build == "" && Commit == "" {
		return Version + "（开发版）"
	}
	return Version + " (" + strings.Trim(Build+" · "+Commit, " ·") + ")"
}
