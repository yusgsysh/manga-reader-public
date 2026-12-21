package exhentai

import (
	"fmt"
	"strings"
	"testing"
)

// detailsHTML builds a representative gallery page: seven metadata rows,
// rating/torrent counters and a tag list large enough to dominate parsing.
func detailsHTML(tags int) string {
	var b strings.Builder
	b.WriteString(`<html><body>`)
	b.WriteString(`<div id="gd1"><div style="background:url(https://cdn.example/cover.jpg) -0px -0px no-repeat"></div></div>`)
	b.WriteString(`<div id="gn">Test Gallery</div><div id="gj">テスト</div>`)
	b.WriteString(`<div id="gdc"><div>Doujinshi</div></div>`)
	b.WriteString(`<div id="gdn"><a href="/uploader">uploader</a></div>`)
	b.WriteString(`<div id="gdd"><table><tbody>`)
	for _, cell := range []string{"2024-01-02 03:04", "123456", "Visible", "Japanese <span>TR</span>", "12.3 MB", "24 pages", "99 times"} {
		fmt.Fprintf(&b, `<tr><td class="gdt1">label</td><td class="gdt2">%s</td></tr>`, cell)
	}
	b.WriteString(`</tbody></table></div>`)
	b.WriteString(`<div id="rating_count">321</div><div id="rating_label">Average: 4.75</div>`)
	b.WriteString(`<a onclick="return gallerytorrents.php?gid=1">Torrent Download (7)</a>`)
	b.WriteString(`<div id="taglist"><table><tbody><tr><td>artist:</td><td>`)
	for i := 0; i < tags; i++ {
		fmt.Fprintf(&b, `<div><a href="/tag/%d">tag-%d</a></div>`, i, i)
	}
	b.WriteString(`</td></tr></tbody></table></div>`)
	b.WriteString(`</body></html>`)
	return b.String()
}

func TestParseGalleryDetailClassifiesAuthPages(t *testing.T) {
	cases := []struct {
		name string
		html string
		want DetailClass
	}{
		{"sad panda", `<html><head></head><body></body></html>`, DetailSadPanda},
		{"ip banned", `<html><body>This IP address has been temporarily banned</body></html>`, DetailIPBanned},
		{"normal", `<html><body><div id="gn">ok</div></body></html>`, DetailOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := ParseGalleryDetail("https://exhentai.org/g/1/tok/", []byte(tc.html)); got != tc.want {
				t.Fatalf("class = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestParseGalleryDetailWithoutTbody covers upstream pages that omit the
// implicit <tbody> element. Browsers insert it while parsing, so the old
// goquery selectors matched, but the streaming tokenizer sees the raw source and
// must not depend on it.
func TestParseGalleryDetailWithoutTbody(t *testing.T) {
	page := strings.ReplaceAll(detailsHTML(3), "<tbody>", "")
	page = strings.ReplaceAll(page, "</tbody>", "")

	detail, class := ParseGalleryDetail("https://e-hentai.org/g/123456/abcdef1234/", []byte(page))
	if class != DetailOK {
		t.Fatalf("class = %d, want detailOK", class)
	}
	if detail.Length != 24 {
		t.Errorf("Length = %d, want 24", detail.Length)
	}
	if detail.Favorited != 99 {
		t.Errorf("Favorited = %d, want 99", detail.Favorited)
	}
	if detail.Posted != "2024-01-02 03:04" || detail.Language != "Japanese" || detail.Translated != "TR" {
		t.Errorf("metadata = posted %q language %q translated %q", detail.Posted, detail.Language, detail.Translated)
	}
	if len(detail.Tags) != 3 {
		t.Fatalf("tags = %d, want 3", len(detail.Tags))
	}
	if detail.Tags[0].Namespace != "artist" || detail.Tags[0].Name != "tag-0" {
		t.Errorf("tag[0] = %+v", detail.Tags[0])
	}
}

func TestParseGalleryDetailMissingFieldsDoesNotPanic(t *testing.T) {
	detail, class := ParseGalleryDetail("https://exhentai.org/g/2/tok/", []byte(`<html><body><div id="gn">Only title</div></body></html>`))
	if class != DetailOK || detail.Title != "Only title" || len(detail.Tags) != 0 {
		t.Fatalf("detail = %+v class=%d", detail, class)
	}
	if detail.Parent != 0 || detail.Length != 0 || detail.Favorited != 0 || detail.Rating != 0 {
		t.Fatalf("zero fields = %+v", detail)
	}
}

// BenchmarkParseGalleryDetail measures the tokenizer itself, without HTTP.
func BenchmarkParseGalleryDetail(b *testing.B) {
	data := []byte(detailsHTML(200))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _ = ParseGalleryDetail("https://exhentai.org/g/10/tok/", data); false {
			b.Fatal("unreachable")
		}
	}
}
