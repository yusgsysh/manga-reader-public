package exhentai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"manga-reader/internal/model"
)

// TestStreamGalleryPagesPreservesOrder checks that fetching thumbnail pages in
// parallel does not reorder the emitted page list, even when a later page
// responds before an earlier one.
func TestStreamGalleryPagesPreservesOrder(t *testing.T) {
	const (
		total   = 200
		perPage = 40
	)
	links := func(start int) string {
		var b strings.Builder
		b.WriteString(`<div id="gdt">`)
		for i := 0; i < perPage; i++ {
			fmt.Fprintf(&b, `<a href="/s/x/%d-%d">p</a>`, start+i, start+i)
		}
		b.WriteString(`</div>`)
		return b.String()
	}
	first := `<div class="gpc">Showing 1 - 40 of 200 images</div>` + links(0)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := strconv.Atoi(r.URL.Query().Get("p"))
		switch p {
		case 0:
			fmt.Fprint(w, first)
		case 1:
			time.Sleep(20 * time.Millisecond) // finishes after p=2
			fmt.Fprint(w, links(40))
		case 2:
			time.Sleep(5 * time.Millisecond)
			fmt.Fprint(w, links(80))
		case 3:
			fmt.Fprint(w, links(120))
		case 4:
			fmt.Fprint(w, links(160))
		default:
			fmt.Fprint(w, `<div id="gdt"></div>`)
		}
	}))
	defer srv.Close()

	var got []string
	err := StreamGalleryPages(context.Background(), srv.Client(), srv.URL+"/g/1/tok", func(total int, urls []string, _ []model.GalleryPageThumb) error {
		got = append(got, urls...)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamGalleryPages: %v", err)
	}
	if len(got) != total {
		t.Fatalf("got %d URLs, want %d", len(got), total)
	}
	for i, u := range got {
		if want := fmt.Sprintf("/s/x/%d-%d", i, i); u != want {
			t.Fatalf("urls[%d] = %q, want %q", i, u, want)
		}
	}
}

// TestStreamGalleryPagesFetchesInParallel proves the walk actually overlaps
// upstream requests instead of fetching pages one by one.
func TestStreamGalleryPagesFetchesInParallel(t *testing.T) {
	const (
		total   = 200
		perPage = 40
	)
	links := func(start int) string {
		var b strings.Builder
		b.WriteString(`<div id="gdt">`)
		for i := 0; i < perPage; i++ {
			fmt.Fprintf(&b, `<a href="/s/x/%d-%d">p</a>`, start+i, start+i)
		}
		b.WriteString(`</div>`)
		return b.String()
	}
	first := `<div class="gpc">Showing 1 - 40 of 200 images</div>` + links(0)

	var inFlight, maxInFlight atomic.Int32
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		mu.Lock()
		if n > maxInFlight.Load() {
			maxInFlight.Store(n)
		}
		mu.Unlock()
		defer inFlight.Add(-1)
		time.Sleep(20 * time.Millisecond)
		p, _ := strconv.Atoi(r.URL.Query().Get("p"))
		if p == 0 {
			fmt.Fprint(w, first)
			return
		}
		fmt.Fprint(w, links(p*perPage))
	}))
	defer srv.Close()

	if err := StreamGalleryPages(context.Background(), srv.Client(), srv.URL+"/g/1/tok", func(int, []string, []model.GalleryPageThumb) error {
		return nil
	}); err != nil {
		t.Fatalf("StreamGalleryPages: %v", err)
	}
	if got := maxInFlight.Load(); got < 2 {
		t.Fatalf("max in-flight requests = %d, want >= 2", got)
	}
}
