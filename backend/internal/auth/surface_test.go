package auth

import "testing"

// TestPublicAPISurfaceIsExact turns "default deny" into a checked invariant.
// Making a route public is a security decision: this test forces the diff to
// touch an explicit allowlist, and it fails if a route is silently added or
// removed.
func TestPublicAPISurfaceIsExact(t *testing.T) {
	want := []string{
		"/api/auth/login",
		"/api/auth/register",
		"/api/auth/status",
		"/api/auth/refresh",
		"/api/auth/passkey/login/begin",
		"/api/auth/passkey/login/finish",
		"/api/auth/totp/verify",
		"/api/sync/push",
		"/api/sync/events",
	}
	if len(publicAPIs) != len(want) {
		t.Fatalf("public API set has %d entries, want %d; update this checklist deliberately", len(publicAPIs), len(want))
	}
	for _, route := range want {
		if !IsPublicAPI(route) {
			t.Errorf("%s must be public", route)
		}
	}
	for route := range publicAPIs {
		found := false
		for _, w := range want {
			if route == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("unexpected public route %s", route)
		}
	}
	if IsPublicAPI("/api/bookshelf") || IsPublicAPI("/api/admin/users") {
		t.Fatal("user data routes must never be public")
	}
}
