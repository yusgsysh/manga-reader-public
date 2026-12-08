package handler

import "testing"

// Cache keys are truncated in logs. The helper must never panic on a short or
// empty key: object-store keys are prefixes plus a hex digest today, but a
// caller-side change must not turn logging into a runtime crash.
func TestLogKeyPrefix(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{name: "empty", key: "", want: ""},
		{name: "shorter than the cap", key: "abc", want: "abc"},
		{name: "exactly the cap", key: "0123456789abcdef", want: "0123456789abcdef"},
		{name: "longer than the cap", key: "images/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", want: "images/aaaaaaaaa"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logKeyPrefix(tt.key); got != tt.want {
				t.Fatalf("logKeyPrefix(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}
