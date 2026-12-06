package handler

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var cacheControlLiteral = regexp.MustCompile(`Header\("Cache-Control",\s*"([^"]*)"`)

// TestHandlersNeverEmitSharedImageCacheHeaders guards the privacy invariant
// that image bytes belong to one user. Literal Cache-Control values in the
// handler package may not be shared-cacheable; the image paths use the
// private helpers from internal/ttl. Static web assets (internal/web) are the
// only intentional public cache.
func TestHandlersNeverEmitSharedImageCacheHeaders(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range cacheControlLiteral.FindAllStringSubmatch(string(data), -1) {
			value := m[1]
			if strings.Contains(value, "public") || strings.HasPrefix(value, "max-age") {
				t.Errorf("%s sets a shared Cache-Control value %q", name, value)
			}
		}
	}
}
