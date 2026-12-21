package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"manga-reader/internal/exhentai"
	"manga-reader/internal/usercookie"
)

func scrapeStatusErr(t *testing.T, code int) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	_, _, err := exhentai.ScrapePageImageURL(context.Background(), srv.Client(), srv.URL+"/s/a/1-1")
	if err == nil {
		t.Fatalf("expected error for HTTP %d", code)
	}
	return err
}

func TestClassifyCookieVerify(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus string
		conclusive bool
	}{
		{"valid", nil, usercookie.StatusValid, true},
		{"sad panda", exhentai.ErrSadPanda, usercookie.StatusInvalid, true},
		{"ip banned", exhentai.ErrIPBanned, usercookie.StatusInvalid, true},
		{"forbidden 4xx", scrapeStatusErr(t, http.StatusForbidden), usercookie.StatusInvalid, true},
		{"network failure", errors.New("dial tcp: connection refused"), "", false},
		{"timeout", context.DeadlineExceeded, "", false},
		{"request timeout status", scrapeStatusErr(t, http.StatusRequestTimeout), "", false},
		{"rate limit", scrapeStatusErr(t, http.StatusTooManyRequests), "", false},
		{"upstream 5xx", scrapeStatusErr(t, http.StatusBadGateway), "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, conclusive := classifyCookieVerify(tt.err)
			if status != tt.wantStatus || conclusive != tt.conclusive {
				t.Fatalf("classifyCookieVerify(%v) = (%q, %v), want (%q, %v)",
					tt.err, status, conclusive, tt.wantStatus, tt.conclusive)
			}
		})
	}
}
