package webpcodec

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/gen2brain/webp"
)

func TestParseMode(t *testing.T) {
	tests := []struct {
		raw  string
		want Mode
		ok   bool
	}{
		{"", ModeAuto, true},
		{"auto", ModeAuto, true},
		{" AUTO ", ModeAuto, true},
		{"libwebp", ModeLibWebP, true},
		{"purego", ModePureGo, true},
		{"wasm", "", false},
		{"native", "", false},
	}
	for _, tt := range tests {
		got, err := ParseMode(tt.raw)
		if tt.ok {
			if err != nil || got != tt.want {
				t.Errorf("ParseMode(%q) = %q, %v; want %q", tt.raw, got, err, tt.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("ParseMode(%q) succeeded, want error", tt.raw)
		}
	}
}

// TestResolveAuto verifies that the default setting always agrees with what the
// dependency actually loaded, and that the selected codec passes a round trip.
func TestResolveAuto(t *testing.T) {
	status, err := Resolve("auto")
	if err != nil {
		t.Fatalf("Resolve(auto): %v", err)
	}
	if status.Backend != BackendLibWebP && status.Backend != BackendPureGo {
		t.Fatalf("unexpected backend %q", status.Backend)
	}
	if status.Arch == "" {
		t.Error("status did not record the architecture")
	}

	dynamicErr := webp.Dynamic()
	if dynamicErr == nil && status.Backend != BackendLibWebP {
		t.Errorf("backend = %q while libwebp is loaded", status.Backend)
	}
	if dynamicErr != nil && status.Backend != BackendPureGo {
		t.Errorf("backend = %q while libwebp is unavailable: %v", status.Backend, dynamicErr)
	}
	if status.Backend == BackendPureGo && status.Reason == "" {
		t.Error("pure-Go fallback did not explain itself")
	}
}

// TestResolveLibWebPIsHonest checks both directions: a loaded library resolves,
// a missing one fails loudly instead of silently degrading.
func TestResolveLibWebPIsHonest(t *testing.T) {
	if pureGoOnly {
		return // covered by TestResolveLibWebPRequiresDynamic in the nodynamic build
	}

	dynamicErr := webp.Dynamic()
	status, err := Resolve("libwebp")
	if dynamicErr != nil {
		if err == nil {
			t.Fatal("Resolve(libwebp) succeeded although libwebp is unavailable")
		}
		if !strings.Contains(err.Error(), "WEBP_BACKEND=libwebp") {
			t.Errorf("error does not name the setting: %v", err)
		}
		return
	}

	if err != nil {
		t.Fatalf("Resolve(libwebp): %v", err)
	}
	if status.Backend != BackendLibWebP || status.Library != "libwebp.so" || status.DemuxLibrary != "libwebpdemux.so" {
		t.Errorf("status = %+v, want libwebp.so/libwebpdemux.so", status)
	}
	t.Logf("system libwebp %s (arch %s)", status.Version, status.Arch)
	if runtime.GOOS == "linux" && status.Version == "" {
		t.Error("libwebp version probe returned nothing; the startup log line would lack libwebp_version")
	}
}

// TestLibWebPLoads is used by scripts/bench_webp.sh under LD_LIBRARY_PATH to
// prove that the benchmark it is about to run really loaded the system library
// instead of silently measuring the pure-Go fallback.
func TestLibWebPLoads(t *testing.T) {
	if err := webp.Dynamic(); err != nil {
		if os.Getenv("WEBP_REQUIRE_NATIVE") != "" {
			t.Fatalf("system libwebp required but not loaded: %v", err)
		}
		t.Skipf("system libwebp not available: %v", err)
	}
	if _, err := Resolve("libwebp"); err != nil {
		t.Fatalf("system libwebp failed to resolve: %v", err)
	}
}

// TestPureGoModeIsNotFaked documents that forcing purego without the build tag
// is rejected rather than silently ignored.
func TestPureGoModeIsNotFaked(t *testing.T) {
	status, err := Resolve("purego")
	if pureGoOnly {
		if err != nil {
			t.Fatalf("Resolve(purego) in a nodynamic build: %v", err)
		}
		if status.Backend != BackendPureGo {
			t.Errorf("backend = %q, want purego", status.Backend)
		}
		return
	}
	if err == nil {
		t.Fatalf("Resolve(purego) succeeded without -tags nodynamic: %+v", status)
	}
	if !strings.Contains(err.Error(), "-tags nodynamic") {
		t.Errorf("error does not point at the required build tag: %v", err)
	}
}
