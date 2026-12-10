// Package webpcodec reports which WebP codec backend github.com/gen2brain/webp
// selected for this process and verifies it with a real encode/decode before
// the server starts serving.
//
// The dependency picks its backend in init(): if both libwebp.so and
// libwebpdemux.so load through purego it uses the system C library (SIMD);
// otherwise it uses its pure-Go wasm2go translation. That choice is made
// once, before main runs, and Dynamic() only exposes the loading error.
// There is no runtime switch, so WEBP_BACKEND=purego requires a binary built
// with -tags nodynamic and WEBP_BACKEND=libwebp is enforced here at startup.
package webpcodec

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"runtime"
	"strings"

	"github.com/gen2brain/webp"
)

// Mode is the operator-facing WEBP_BACKEND setting.
type Mode string

const (
	// ModeAuto prefers the system libwebp and falls back to the pure-Go
	// backend with a warning when the shared libraries cannot be loaded.
	ModeAuto Mode = "auto"
	// ModeLibWebP requires the system libwebp; startup fails when it is not
	// loaded or fails the round-trip self-test.
	ModeLibWebP Mode = "libwebp"
	// ModePureGo requires the pure-Go backend and therefore a binary built
	// with -tags nodynamic.
	ModePureGo Mode = "purego"
)

// Backend is the codec that is actually used for encode and decode.
type Backend string

const (
	BackendLibWebP Backend = "libwebp"
	BackendPureGo  Backend = "purego"
)

// Status describes the resolved backend. Library fields are only set for the
// native backend, and Reason explains a pure-Go fallback.
type Status struct {
	Mode         Mode
	Backend      Backend
	Library      string
	DemuxLibrary string
	Arch         string
	// Version is the system libwebp version ("1.6.0"), when it can be read.
	Version string
	// Reason explains why the pure-Go backend was selected instead of libwebp.
	Reason string
}

// ParseMode validates a WEBP_BACKEND value. Empty means auto.
func ParseMode(raw string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(ModeAuto):
		return ModeAuto, nil
	case string(ModeLibWebP):
		return ModeLibWebP, nil
	case string(ModePureGo):
		return ModePureGo, nil
	default:
		return "", fmt.Errorf("unsupported WEBP_BACKEND %q: use auto, libwebp or purego", raw)
	}
}

// Resolve applies mode and verifies the selected codec with a round trip.
// A loaded-but-broken libwebp is a hard error even in auto mode: once the
// dependency has loaded the shared library it never falls back, so continuing
// would silently break every WebP thumbnail instead of degrading visibly.
func Resolve(raw string) (Status, error) {
	mode, err := ParseMode(raw)
	if err != nil {
		return Status{}, err
	}

	status := Status{
		Mode: mode,
		Arch: runtime.GOARCH,
	}
	dynamicErr := webp.Dynamic()

	switch mode {
	case ModePureGo:
		if !pureGoOnly {
			return Status{}, fmt.Errorf("WEBP_BACKEND=purego requires a binary built with -tags nodynamic: " +
				"gen2brain/webp chooses its backend in init() and offers no runtime switch")
		}
		status.Backend = BackendPureGo
		status.Reason = "built with -tags nodynamic"
	case ModeLibWebP:
		if pureGoOnly {
			return Status{}, fmt.Errorf("WEBP_BACKEND=libwebp is not available in a -tags nodynamic build")
		}
		if dynamicErr != nil {
			return Status{}, fmt.Errorf("WEBP_BACKEND=libwebp but the system libwebp could not be loaded: %w"+
				" (install libwebp and libwebpdemux plus unversioned libwebp.so/libwebpdemux.so symlinks, or use WEBP_BACKEND=auto)", dynamicErr)
		}
		status.Backend = BackendLibWebP
		status.Library = "libwebp.so"
		status.DemuxLibrary = "libwebpdemux.so"
		status.Version = libwebpVersion()
	case ModeAuto:
		switch {
		case pureGoOnly:
			status.Backend = BackendPureGo
			status.Reason = "built with -tags nodynamic"
		case dynamicErr != nil:
			status.Backend = BackendPureGo
			status.Reason = fmt.Sprintf("system libwebp unavailable: %v", dynamicErr)
		default:
			status.Backend = BackendLibWebP
			status.Library = "libwebp.so"
			status.DemuxLibrary = "libwebpdemux.so"
			status.Version = libwebpVersion()
		}
	}

	if err := selfTest(); err != nil {
		if status.Backend == BackendLibWebP {
			return Status{}, fmt.Errorf("system libwebp loaded but failed the WebP round-trip self-test: %w", err)
		}
		return Status{}, fmt.Errorf("pure-Go WebP backend failed the round-trip self-test: %w", err)
	}
	return status, nil
}

// Log records the backend at startup. The native path is Info like the rest of
// the startup banner; a fallback is Warn so it stays visible at the default
// LOG_LEVEL=warn.
func (s Status) Log(logger *slog.Logger) {
	attrs := []any{
		"backend", string(s.Backend),
		"mode", string(s.Mode),
		"arch", s.Arch,
	}
	if s.Backend == BackendLibWebP {
		attrs = append(attrs,
			"library", s.Library,
			"demux_library", s.DemuxLibrary,
		)
		if s.Version != "" {
			attrs = append(attrs, "libwebp_version", s.Version)
		}
		logger.Info("WebP backend: libwebp", attrs...)
		return
	}
	if s.Reason != "" {
		attrs = append(attrs, "reason", s.Reason)
	}
	if s.Mode == ModePureGo {
		logger.Info("WebP backend: purego", attrs...)
		return
	}
	logger.Warn("WebP backend: purego", attrs...)
}

// selfTest encodes a tiny image with an alpha hole and decodes it again. This
// exercises the exact encoder/decoder ABI the wrapper calls, which a successful
// dlopen does not prove: an incompatible libwebp loads fine and then fails
// every encode. The checks stay coarse (dimensions and alpha) so libwebp
// version-to-version pixel noise cannot make startup flaky.
func selfTest() error {
	const size = 8

	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 32),
				G: uint8(y * 32),
				B: 128,
				A: 255,
			})
		}
	}
	// One transparent corner proves the alpha plane survives the codec.
	img.SetNRGBA(0, 0, color.NRGBA{})

	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: 80}); err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	if buf.Len() == 0 {
		return fmt.Errorf("encode produced no data")
	}

	decoded, err := webp.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if got := decoded.Bounds(); got.Dx() != size || got.Dy() != size {
		return fmt.Errorf("decoded bounds = %v, want %dx%d", got, size, size)
	}
	if _, _, _, a := decoded.At(0, 0).RGBA(); a > 0x1000 {
		return fmt.Errorf("transparent pixel decoded with alpha %d", a)
	}
	if _, _, _, a := decoded.At(size/2, size/2).RGBA(); a < 0x8000 {
		return fmt.Errorf("opaque pixel decoded with alpha %d", a)
	}
	return nil
}
