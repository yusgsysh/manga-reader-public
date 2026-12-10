//go:build nodynamic

package webpcodec

import (
	"strings"
	"testing"
)

func TestResolveLibWebPRequiresDynamic(t *testing.T) {
	if _, err := Resolve("libwebp"); err == nil {
		t.Fatal("Resolve(libwebp) succeeded in a -tags nodynamic build")
	} else if !strings.Contains(err.Error(), "nodynamic") {
		t.Errorf("error does not mention the build tag: %v", err)
	}

	status, err := Resolve("auto")
	if err != nil {
		t.Fatalf("Resolve(auto): %v", err)
	}
	if status.Backend != BackendPureGo {
		t.Errorf("backend = %q, want purego in a nodynamic build", status.Backend)
	}
	if !strings.Contains(status.Reason, "nodynamic") {
		t.Errorf("reason = %q, want the build tag", status.Reason)
	}
}
