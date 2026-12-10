//go:build linux && !nodynamic

package webpcodec

import (
	"fmt"

	"github.com/ebitengine/purego"
)

// libwebpVersion reports the system libwebp version without trusting the
// package manager: it asks the loaded library through its public API. Any
// failure returns "" and never fails startup; the round-trip self-test is what
// decides whether the library is usable.
func libwebpVersion() (version string) {
	handle, err := purego.Dlopen("libwebp.so", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return ""
	}
	defer func() {
		_ = purego.Dlclose(handle)
		if recover() != nil {
			version = ""
		}
	}()

	var encoderVersion func() int32
	purego.RegisterLibFunc(&encoderVersion, handle, "WebPGetEncoderVersion")
	v := encoderVersion()

	return fmt.Sprintf("%d.%d.%d", (v>>16)&0xff, (v>>8)&0xff, v&0xff)
}
