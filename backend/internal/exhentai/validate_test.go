package exhentai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestValidatePageThumbnailURL(t *testing.T) {
	valid := []string{
		"https://zoycbewnml.hath.network/c2/nu/1-0.webp",
		"https://ehgt.org/a.webp",
		"https://sub.e-hentai.org/a.webp",
		"https://exhentai.org/a.webp",
	}
	for _, u := range valid {
		if err := ValidatePageThumbnailURL(u); err != nil {
			t.Errorf("ValidatePageThumbnailURL(%q) = %v, want nil", u, err)
		}
	}

	invalid := []string{
		"",
		"http://cdn.hath.network/a.webp",
		"https://evil.example.com/a.webp",
		"https://evilhath.network/a.webp",
		"https://localhost/a.webp",
		"https://192.168.1.1/a.webp",
	}
	for _, u := range invalid {
		if err := ValidatePageThumbnailURL(u); err == nil {
			t.Errorf("ValidatePageThumbnailURL(%q) = nil, want error", u)
		}
	}
}

func TestVerifySession_MapsAuthStates(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantErr    error
		wantStatus int
		permanent  bool
	}{
		{name: "authenticated", status: http.StatusOK, body: myTagsFixture},
		{name: "sad panda", status: http.StatusOK, body: sadPandaPage, wantErr: ErrSadPanda, permanent: true},
		{name: "empty body", status: http.StatusOK, body: "", wantErr: ErrSadPanda, permanent: true},
		{name: "ip banned", status: http.StatusOK, body: `<html><body>This IP address has been temporarily banned</body></html>`, wantErr: ErrIPBanned, permanent: true},
		{name: "forbidden", status: http.StatusForbidden, wantStatus: http.StatusForbidden, permanent: true},
		{name: "rate limited", status: http.StatusTooManyRequests, wantStatus: http.StatusTooManyRequests, permanent: true},
		{name: "server error", status: http.StatusInternalServerError, wantStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()

			err := VerifySession(context.Background(), newRewriteClient(srv.URL))
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			} else if tt.wantStatus != 0 {
				if got := HTTPStatusCode(err); got != tt.wantStatus {
					t.Fatalf("HTTPStatusCode = %d, want %d (err=%v)", got, tt.wantStatus, err)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := IsPermanentUpstreamError(err); got != tt.permanent {
				t.Errorf("IsPermanentUpstreamError = %v, want %v (err=%v)", got, tt.permanent, err)
			}
		})
	}
}

func TestVerifySession_HealsStaleIgneous(t *testing.T) {
	resetHealGate(t)

	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := ""
		if c, err := r.Cookie("igneous"); err == nil {
			value = c.Value
		}
		mu.Lock()
		sent = append(sent, value)
		mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "igneous", Value: "fresh", Path: "/"})
		w.Header().Set("Content-Type", "text/html")
		if value == "stale" {
			fmt.Fprint(w, sadPandaPage)
			return
		}
		fmt.Fprint(w, myTagsFixture)
	}))
	defer srv.Close()

	client := clientWithCookies(t, ExhentaiURL,
		&http.Cookie{Name: "ipb_member_id", Value: "1"},
		&http.Cookie{Name: "igneous", Value: "stale"},
	)
	client.Transport = &rewriteTransport{mockURL: srv.URL}

	if err := VerifySession(context.Background(), client); err != nil {
		t.Fatalf("VerifySession: %v", err)
	}
	if len(sent) != 2 || sent[0] != "stale" || sent[1] != "" {
		t.Fatalf("sent igneous = %q, want [stale \"\"]", sent)
	}
}
