package exhentai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestBuildNlFallbackURL(t *testing.T) {
	tests := []struct {
		name     string
		pageURL  string
		onclick  string
		expected string
	}{
		{"with nl code", "https://exhentai.org/s/abc123/3138775-1", `return nl('SZF-483294')`, "https://exhentai.org/s/abc123/3138775-1?nl=SZF-483294"},
		{"with existing query params", "https://exhentai.org/s/abc123/3138775-1?param=value", `return nl('XYZ-999')`, "https://exhentai.org/s/abc123/3138775-1?param=value&nl=XYZ-999"},
		{"empty onclick", "https://exhentai.org/s/abc123/3138775-1", "", ""},
		{"non-matching onclick", "https://exhentai.org/s/abc123/3138775-1", "return somethingElse('test')", ""},
		{"invalid URL", "://invalid", `return nl('ABC-123')`, ""},
		{"escapes nl token in query", "https://exhentai.org/s/abc/1-1", `return nl('A+B/C=1')`, "https://exhentai.org/s/abc/1-1?nl=A%2BB%2FC%3D1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildNlFallbackURL(tt.pageURL, tt.onclick)
			if got != tt.expected {
				t.Errorf("BuildNlFallbackURL(%q, %q) = %q, want %q", tt.pageURL, tt.onclick, got, tt.expected)
			}
		})
	}
}

// A non-OK page response must surface as a status-classified error so callers
// treat it as permanent and self-heal via a gallery refresh, rather than the
// generic parse failure.
func TestScrapePageImageURL_NonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, _, err := ScrapePageImageURL(context.Background(), srv.Client(), srv.URL+"/s/abc/123-1")
	if err == nil {
		t.Fatal("expected error for 404 page response")
	}
	if got := HTTPStatusCode(err); got != http.StatusNotFound {
		t.Errorf("HTTPStatusCode = %d, want %d", got, http.StatusNotFound)
	}
	if !IsPermanentUpstreamError(err) {
		t.Error("404 page response should be a permanent upstream error")
	}
}

func TestScrapePageImageURL_OKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><div id="imgd"><img id="img" src="https://example.com/a.webp"/></div></body></html>`))
	}))
	defer srv.Close()

	imgURL, fallbackURL, err := ScrapePageImageURL(context.Background(), srv.Client(), srv.URL+"/s/abc/123-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if imgURL != "https://example.com/a.webp" {
		t.Errorf("imgURL = %q, want %q", imgURL, "https://example.com/a.webp")
	}
	if fallbackURL != "" {
		t.Errorf("fallbackURL = %q, want empty", fallbackURL)
	}
}

// A stale igneous cookie makes the image page return sad panda while the
// credentials are still valid. The scrape must drop the cookie, retry once,
// and parse the retried document instead of reporting a parse failure.
func TestScrapePageImageURL_HealsStaleIgneous(t *testing.T) {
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
		if value == "stale" {
			http.SetCookie(w, &http.Cookie{Name: "igneous", Value: "fresh", Path: "/"})
			fmt.Fprint(w, sadPandaPage)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "igneous", Value: "fresh", Path: "/"})
		fmt.Fprint(w, `<html><body><div id="imgd"><img id="img" src="https://example.com/a.webp"/></div></body></html>`)
	}))
	defer srv.Close()

	client := clientWithCookies(t, srv.URL,
		&http.Cookie{Name: "ipb_member_id", Value: "1"},
		&http.Cookie{Name: "igneous", Value: "stale"},
	)

	imgURL, _, err := ScrapePageImageURL(context.Background(), client, srv.URL+"/s/abc/123-1")
	if err != nil {
		t.Fatalf("ScrapePageImageURL: %v", err)
	}
	if imgURL != "https://example.com/a.webp" {
		t.Errorf("imgURL = %q, want image URL after heal", imgURL)
	}
	if len(sent) != 2 || sent[0] != "stale" || sent[1] != "" {
		t.Errorf("sent igneous values = %q, want [stale \"\"]", sent)
	}
}

// A content page without the image markup is a parse failure about changed or
// unexpected content, not a sad-panda session rejection: the scrape must not
// drop a valid igneous cookie, retry, or mark the error permanent.
func TestScrapePageImageURL_UnexpectedContentIsNotSadPanda(t *testing.T) {
	resetHealGate(t)

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body><div id="content">layout changed</div></body></html>`)
	}))
	defer srv.Close()

	client := clientWithCookies(t, srv.URL,
		&http.Cookie{Name: "ipb_member_id", Value: "1"},
		&http.Cookie{Name: "igneous", Value: "valid"},
	)
	_, _, err := ScrapePageImageURL(context.Background(), client, srv.URL+"/s/abc/123-1")
	if err == nil {
		t.Fatal("expected error for page without image markup")
	}
	if errors.Is(err, ErrSadPanda) {
		t.Fatalf("unexpected content page classified as sad panda: %v", err)
	}
	if IsPermanentUpstreamError(err) {
		t.Fatalf("content parse failure marked permanent: %v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1 (no igneous heal retry)", got)
	}
	if !hasCookie(client, srv.URL, "igneous") {
		t.Fatal("valid igneous cookie was dropped")
	}
}

func TestScrapePageImageURL_ClassifiesIPBan(t *testing.T) {
	resetHealGate(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><body>This IP address has been temporarily banned for excessive pageloads.</body></html>`)
	}))
	defer srv.Close()

	_, _, err := ScrapePageImageURL(context.Background(), srv.Client(), srv.URL+"/s/abc/123-1")
	if !errors.Is(err, ErrIPBanned) {
		t.Fatalf("error = %v, want ErrIPBanned", err)
	}
}

func TestProxyImageStream_ReadsBody(t *testing.T) {
	want := []byte("0123456789abcdef")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write(want)
	}))
	defer srv.Close()

	stream, err := ProxyImageStream(context.Background(), srv.Client(), srv.URL+"/img.webp")
	if err != nil {
		t.Fatalf("ProxyImageStream: %v", err)
	}
	defer stream.Body.Close()

	if stream.ContentType != "image/webp" {
		t.Errorf("ContentType = %q, want image/webp", stream.ContentType)
	}
	if stream.Size != int64(len(want)) {
		t.Errorf("Size = %d, want %d", stream.Size, len(want))
	}
	got, err := io.ReadAll(stream.Body)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("body = %q, want %q", got, want)
	}
}

// An empty 200 body must fail inside ProxyImageStream (via the probe), so
// callers can still retry before any response headers are committed.
func TestProxyImageStream_EmptyBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	stream, err := ProxyImageStream(context.Background(), srv.Client(), srv.URL+"/img.webp")
	if err == nil {
		stream.Body.Close()
		t.Fatal("expected error for empty body")
	}
}

func TestProxyImageStream_NonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	stream, err := ProxyImageStream(context.Background(), srv.Client(), srv.URL+"/img.webp")
	if err == nil {
		stream.Body.Close()
		t.Fatal("expected error for 500 response")
	}
	if got := HTTPStatusCode(err); got != http.StatusInternalServerError {
		t.Errorf("HTTPStatusCode = %d, want %d", got, http.StatusInternalServerError)
	}
}

// Bodies shorter than the 512-byte probe must still stream (e.g. tiny
// images), with the probe bytes replayed in front of the connection body.
func TestProxyImageStream_ShortBody(t *testing.T) {
	want := []byte("tiny")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write(want)
	}))
	defer srv.Close()

	stream, err := ProxyImageStream(context.Background(), srv.Client(), srv.URL+"/img.webp")
	if err != nil {
		t.Fatalf("ProxyImageStream: %v", err)
	}
	defer stream.Body.Close()
	got, err := io.ReadAll(stream.Body)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("body = %q, want %q", got, want)
	}
}
