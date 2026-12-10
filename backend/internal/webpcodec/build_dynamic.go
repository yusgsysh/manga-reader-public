//go:build !nodynamic

package webpcodec

// pureGoOnly is false for the default build: gen2brain/webp may use the system
// libwebp. The nodynamic counterpart flips it.
const pureGoOnly = false
