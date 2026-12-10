//go:build !linux || nodynamic

package webpcodec

// libwebpVersion is only probed on Linux, where the deployment image runs.
// Other platforms and pure-Go builds simply omit the version line.
func libwebpVersion() string { return "" }
