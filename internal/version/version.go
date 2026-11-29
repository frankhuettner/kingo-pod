// Package version holds kingo's version. Release builds set it from the
// VERSION file with -ldflags "-X …/internal/version.Version=…" (scripts/build.sh).
package version

// Version is "dev" in a plain `go build` or `go run`.
var Version = "dev"
