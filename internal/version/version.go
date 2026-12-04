// Package version holds the build version, set with -ldflags at release time.
package version

// Version is overwritten at build time: go build -ldflags "-X github.com/EntropicEquanimity/antro/internal/version.Version=v0.1.0"
var Version = "dev"
