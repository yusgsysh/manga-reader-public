package exhentai

import (
	"fmt"
	"strings"
	"testing"

	"manga-reader/internal/model"
)

func TestParseListingCompactFields(t *testing.T) {
	results, err := parseGalleryListResults(benchListingCompactHTML(2))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	got := results[0]
	want := model.SearchResult{
		Domain:    "exhentai.org",
		GalleryID: 3000,
		Token:     "tok0000",
		Cat:       "Doujinshi",
		Cover:     "https://cdn.example/thumb0.jpg",
		Posted:    "2024-01-01",
		Rating:    3,
		URL:       "https://exhentai.org/g/3000/tok0000/",
		Title:     "Gallery 0",
		Tags:      []string{"female:yuri"},
		Uploader:  "user0",
		Pages:     10,
	}
	if got.Domain != want.Domain || got.GalleryID != want.GalleryID || got.Token != want.Token ||
		got.Cat != want.Cat || got.Cover != want.Cover || got.Posted != want.Posted ||
		got.Rating != want.Rating || got.URL != want.URL || got.Title != want.Title ||
		got.Uploader != want.Uploader || got.Pages != want.Pages {
		t.Errorf("result = %+v, want %+v", got, want)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "female:yuri" {
		t.Errorf("tags = %v", got.Tags)
	}
}

func TestParseListingThumbnailFields(t *testing.T) {
	results, err := parseGalleryListResults(benchListingThumbHTML(1))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	got := results[0]
	if got.GalleryID != 4000 || got.Token != "tok0000" || got.Cat != "Doujinshi" {
		t.Errorf("identity/category = %+v", got)
	}
	if got.Title != "Gallery 0" || got.Cover != "https://cdn.example/t0.jpg" {
		t.Errorf("title/cover = %+v", got)
	}
	if got.Posted != "2024-01-01" || got.Pages != 10 || got.Uploader != "user0" {
		t.Errorf("metadata = %+v", got)
	}
	if got.Rating != 4 {
		t.Errorf("rating = %v, want 4", got.Rating)
	}
}

func TestParseListingExtendedFields(t *testing.T) {
	results, err := parseGalleryListResults(benchListingExtendedHTML(1))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	got := results[0]
	if got.GalleryID != 5000 || got.Token != "tok0000" || got.Title != "Gallery 0" {
		t.Errorf("identity/title = %+v", got)
	}
	if got.Cat != "Doujinshi" || got.Cover != "https://cdn.example/e0.jpg" {
		t.Errorf("category/cover = %+v", got)
	}
	if got.Posted != "2024-01-01" || got.Pages != 10 || got.Uploader != "user0" {
		t.Errorf("metadata = %+v", got)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "female:yuri" || got.Tags[1] != "language:english" {
		t.Errorf("tags = %v", got.Tags)
	}
}

func TestParseListingWithoutTbodyAndEntities(t *testing.T) {
	page := string(benchListingCompactHTML(1))
	page = strings.Replace(page, "<tbody>", "", 1)
	page = strings.Replace(page, "</tbody>", "", 1)
	page = strings.Replace(page, "Gallery 0", "Gallery &amp; 0", 1)
	page = strings.Replace(page, `title="female:yuri"`, `title="female:yuri &amp; more"`, 1)
	results, err := parseGalleryListResults([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	if results[0].Title != "Gallery & 0" {
		t.Errorf("title = %q, want entity-decoded", results[0].Title)
	}
	if len(results[0].Tags) != 1 || results[0].Tags[0] != "female:yuri & more" {
		t.Errorf("tags = %v, want entity-decoded", results[0].Tags)
	}
}

func TestParseListingEmptyTable(t *testing.T) {
	if _, err := parseGalleryListResults([]byte(`<html><body><table class="itg gltc"><tbody></tbody></table></body></html>`)); err == nil {
		t.Fatal("empty table should error like the old selector pass")
	}
	results, err := parseGalleryListResults([]byte(`<html><body><table class="itg gltc"><tbody><tr><th>header</th></tr></tbody></table></body></html>`))
	if err != nil || len(results) != 0 {
		t.Fatalf("header-only table = %v, %v; want empty, nil", results, err)
	}
}

func TestParseSearchFieldsAndNoHits(t *testing.T) {
	p := scanListPage(benchSearchHTML(2), true)
	if !p.searchTotalOK || p.searchTotal != 1000 {
		t.Fatalf("total = %d ok=%v", p.searchTotal, p.searchTotalOK)
	}
	if p.noHits != "" {
		t.Errorf("noHits = %q", p.noHits)
	}
	results, ok := p.selected()
	if !ok || len(results) != 2 {
		t.Fatalf("results = %d ok=%v", len(results), ok)
	}
	if results[0].GalleryID != 6000 || results[0].Token != "stok0000" || results[0].Title != "Search 0" {
		t.Errorf("result = %+v", results[0])
	}
	if len(results[0].Tags) != 1 || results[0].Tags[0] != "tag:one" {
		t.Errorf("tags = %v", results[0].Tags)
	}
	if results[0].Posted != "2024-02-02" || results[0].Pages != 20 || results[0].Uploader != "su0" {
		t.Errorf("metadata = %+v", results[0])
	}

	noHitsHTML := `<html><body><div class="ido"><div><div class="searchtext"><p>Results</p></div></div><div><p>No unfiltered results found.</p></div></div></body></html>`
	np := scanListPage([]byte(noHitsHTML), true)
	if !strings.Contains(np.noHits, "No unfiltered") {
		t.Errorf("noHits = %q", np.noHits)
	}
}

func TestParseSearchTotalFormats(t *testing.T) {
	page := func(text string) []byte {
		return []byte(`<html><body><div class="ido"><div></div><div><div class="searchtext"><p>` + text + `</p></div></div></div></body></html>`)
	}
	if total, ok := parseSearchTotal(page("Found 1,234 results")); !ok || total != 1234 {
		t.Errorf("comma total = %d, %v", total, ok)
	}
	if total, ok := parseSearchTotal(page("Found thousands of results")); !ok || total != 9999 {
		t.Errorf("thousands total = %d, %v", total, ok)
	}
	if _, ok := parseSearchTotal(page("nothing here")); ok {
		t.Error("missing banner should not parse")
	}
}

func benchListingCompactHTML(rows int) []byte {
	var b strings.Builder
	b.WriteString(`<html><body><div class="ido"><div></div><div>`)
	b.WriteString(`<table class="itg gltc"><tbody><tr><th></th><th>Published</th><th>Title</th></tr>`)
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&b, `<tr>
<td class="gl1c glcat"><div class="cn ct2">Doujinshi</div></td>
<td class="gl2c"><div class="glthumb"><div><img src="https://cdn.example/thumb%d.jpg" /></div><div><div><div class="cn ct2">Doujinshi</div><div>2024-01-01</div></div><div><div class="ir" style="background-position:-32px -1px;opacity:1"></div><div>%d pages</div></div></div></div><div><div>2024-01-01</div><div class="ir" style="background-position:-32px -1px"></div></div></td>
<td class="gl3c glname"><a href="https://exhentai.org/g/%d/tok%04d/"><div class="glink">Gallery %d</div><div><div class="gt" title="female:yuri">yuri</div></div></a></td>
<td class="gl4c glhide"><div><a href="https://exhentai.org/uploader/u%d">user%d</a></div><div>%d pages</div></td>
</tr>`, i, i+10, 3000+i, i, i, i, i, i+10)
	}
	b.WriteString(`</tbody></table><div class="searchnav"><div><a id="dnext" href="https://exhentai.org/?next=9999">Next &gt;</a></div></div></div></div>`)
	b.WriteString(`<script>var prevurl="https://exhentai.org/?prev=1";var nexturl="https://exhentai.org/?next=2";var mindate="2007-03-20";var maxdate="2026-10-01";var rangemin=74;var rangemax=80;var rangespan=2;</script>`)
	b.WriteString(`</body></html>`)
	return []byte(b.String())
}

func benchListingThumbHTML(rows int) []byte {
	var b strings.Builder
	b.WriteString(`<html><body><table class="itg gltm"><tbody>`)
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&b, `<tr>
<td class="gl3m glname"><a href="https://exhentai.org/g/%d/tok%04d/"><div class="glink">Gallery %d</div></a></td>
<td class="gl1m"><div class="cs">Doujinshi</div></td>
<td class="gl2m"><div class="glthumb"><img data-src="https://cdn.example/t%d.jpg" /></div><div class="ir" style="background-position:-16px -1px"></div><div>2024-01-01</div><div>%d pages</div></td>
<td class="gl5m"><div><a href="/uploader/u%d">user%d</a></div><div>%d pages</div></td>
</tr>`, 4000+i, i, i, i, i+10, i, i, i+10)
	}
	b.WriteString(`</tbody></table></body></html>`)
	return []byte(b.String())
}

func benchListingExtendedHTML(rows int) []byte {
	var b strings.Builder
	b.WriteString(`<html><body><table class="itg glte"><tbody>`)
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&b, `<tr>
<td class="gl1e"><img src="https://cdn.example/e%d.jpg" /></td>
<td class="gl2e"><div class="gl3e"><div class="cn">Doujinshi</div><div>2024-01-01</div><div class="ir" style="background-position:-16px -1px"></div><div>%d pages</div><div><a href="https://exhentai.org/uploader/u%d">user%d</a></div></div>
<div class="gl4e glname"><div class="glink">Gallery %d</div><table><tr><td><div title="female:yuri">yuri</div></td><td><div title="language:english">english</div></td></tr></table></div>
<a href="https://exhentai.org/g/%d/tok%04d/">open</a></td>
</tr>`, i, i+10, i, i, i, 5000+i, i)
	}
	b.WriteString(`</tbody></table></body></html>`)
	return []byte(b.String())
}

func benchSearchHTML(rows int) []byte {
	var b strings.Builder
	b.WriteString(`<html><body><div class="ido"><div></div><div><div class="searchtext"><p>Found 1000 results</p></div>`)
	b.WriteString(`<table class="itg gltc"><tbody><tr><th></th><th>Published</th></tr>`)
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&b, `<tr><td class="gl1c glcat"><div class="cn">Manga</div></td><td class="gl2c"><div class="glthumb"><img src="https://cdn.example/s%d.jpg" /></div><div><div>2024-02-02</div></div><div class="ir" style="background-position:-48px -1px"></div><div>%d pages</div></td><td class="gl3c glname"><a href="https://exhentai.org/g/%d/stok%04d/"><div class="glink">Search %d</div><div class="gt" title="tag:one">one</div></a></td><td class="gl4c"><div><a href="/uploader/su%d">su%d</a></div><div>%d pages</div></td></tr>`, i, i+20, 6000+i, i, i, i, i, i+20)
	}
	b.WriteString(`</tbody></table><a id="unext" href="https://exhentai.org/?next=2">Next &gt;</a></div></div></body></html>`)
	return []byte(b.String())
}
