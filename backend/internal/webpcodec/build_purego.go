//go:build nodynamic

package webpcodec

// pureGoOnly is true when the binary is built with -tags nodynamic, which is
// the only way to force gen2brain/webp onto its pure-Go backend.
const pureGoOnly = true
