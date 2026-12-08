package version

import "runtime"

// Build metadata injected via -ldflags at release time.
var (
	Version   = "1.0.0"
	Commit    = "unknown"
	BuildDate = "unknown"
)

// GoVersion returns the Go toolchain version used to compile the exporter.
func GoVersion() string {
	return runtime.Version()
}

// UserAgent returns the HTTP User-Agent header following the Paymos SDK prefix convention.
func UserAgent() string {
	return "paymos-prometheus-exporter/" + Version
}
