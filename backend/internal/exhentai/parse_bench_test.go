package exhentai

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// These fixtures mirror the layouts the parsers must handle. Benchmarks build
// the document themselves so the measurement covers parsing plus extraction,
// which is the path that replaces goquery.

func benchPagesFixture(perPage int) []byte {
	var b strings.Builder
	b.WriteString(`<html><body><div class="gpc">Showing 1 - `)
	b.WriteString(fmt.Sprint(perPage))
	b.WriteString(` of 2000 images</div><div id="gdt">`)
	for i := 0; i < perPage; i++ {
		fmt.Fprintf(&b, `<a href="https://exhentai.org/s/abc%d/1-%d"><div><div title="Page %d" style="width:200px;height:282px;background:transparent url(https://cdn.example/1-0.webp) -%dpx 0 no-repeat"></div></div></a>`, i, i, i, (i%10)*200)
	}
	b.WriteString(`</div></body></html>`)
	return []byte(b.String())
}

var benchPageImageHTML = []byte(`<html><body><div id="imgd"><img id="img" src="https://cdn.example/full.webp"/></div><a href="#" id="loadfail" onclick="return nl('SZF-483294')">Reload</a></body></html>`)

func benchTorrentsHTML(blocks int) []byte {
	var b strings.Builder
	b.WriteString(`<html><body><div id="torrentinfo">`)
	for i := 0; i < blocks; i++ {
		fmt.Fprintf(&b, `<form><div><input type="hidden" name="gtid" value="%d">
<table><tr><td><span>Posted:</span> 2024-01-0%d</td><td><span>Size:</span> 10 MB</td></tr>
<tr><td><span>Seeds:</span> %d</td><td><span>Peers:</span> %d</td><td><span>Downloads:</span> %d</td></tr>
<tr><td><span>Uploader:</span> user%d</td></tr></table>
<a href="https://exhentai.org/torrent/%d/name.torrent">Torrent %d</a></div></form>`, i, i%9+1, i, i+1, i+2, i, 7000+i, i)
	}
	b.WriteString(`</div></body></html>`)
	return []byte(b.String())
}

var benchTorrentInfoHTML = []byte(`<html><body>
<table id="ett"><tr><td>Posted</td><td>2024-01-01</td><td>Seeds</td><td>42</td></tr>
<tr><td>Uploader</td><td>someone</td><td>DLers</td><td>3</td></tr>
<tr><td>Size</td><td>12 MB</td><td>Completes</td><td>9</td></tr></table>
<div id="etd">A comment about this torrent.</div>
<a href="https://exhentai.org/torrent/1/personal.torrent">Personalized Torrent</a>
<a href="https://exhentai.org/torrent/1/redistributable.torrent">Redistributable Torrent</a>
</body></html>`)

func BenchmarkParseGalleryPages(b *testing.B) {
	data := benchPagesFixture(40)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		total, urls, thumbs := parseGalleryDocument(data)
		if len(urls) != 40 || len(thumbs) != 40 || total != 2000 {
			b.Fatalf("parse mismatch: urls=%d thumbs=%d total=%d", len(urls), len(thumbs), total)
		}
	}
}

func benchmarkListing(b *testing.B, data []byte) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := scanListPage(data, false)
		results, ok := p.selected()
		if !ok || len(results) == 0 {
			b.Fatal("no results")
		}
		_ = p.nav
		_ = p.nextURL
	}
}

func BenchmarkParseListingCompact(b *testing.B) { benchmarkListing(b, benchListingCompactHTML(25)) }
func BenchmarkParseListingThumb(b *testing.B)   { benchmarkListing(b, benchListingThumbHTML(25)) }
func BenchmarkParseListingExtended(b *testing.B) {
	benchmarkListing(b, benchListingExtendedHTML(25))
}

func BenchmarkParseSearch(b *testing.B) {
	data := benchSearchHTML(25)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := scanListPage(data, true)
		if !p.searchTotalOK || p.searchTotal != 1000 {
			b.Fatalf("total=%d ok=%v", p.searchTotal, p.searchTotalOK)
		}
		results, ok := p.selected()
		if !ok || len(results) != 25 {
			b.Fatalf("results=%d ok=%v", len(results), ok)
		}
		_ = p.nav
	}
}

func BenchmarkParseListingNav(b *testing.B) {
	page := benchListingCompactHTML(25)
	start := bytes.Index(page, []byte(`<script>`))
	end := bytes.Index(page, []byte(`</script>`)) + len(`</script>`)
	data := page[start:end]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		nav := parseListingNavBytes(data)
		if nav.Prev != "1" || nav.Next != "2" || nav.RangeMin != 74 || nav.RangeSpan != 2 {
			b.Fatalf("unexpected nav: %+v", nav)
		}
	}
}

func BenchmarkParsePageImage(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		img, onclick, ok := parsePageImage(benchPageImageHTML)
		if !ok || img == "" || onclick == "" {
			b.Fatal("parse failed")
		}
	}
}

func BenchmarkParseMyTags(b *testing.B) {
	data := []byte(myTagsFixture)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snapshot, err := parseMyTags(data)
		if err != nil || len(snapshot.Tags) != 3 {
			b.Fatalf("tags=%d err=%v", len(snapshot.Tags), err)
		}
	}
}

func BenchmarkParseGalleryTorrents(b *testing.B) {
	data := benchTorrentsHTML(20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		torrents := parseGalleryTorrents(data)
		if len(torrents) != 20 {
			b.Fatalf("torrents=%d", len(torrents))
		}
	}
}

func BenchmarkParseGalleryTorrentInfo(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		result := parseGalleryTorrentInfo(benchTorrentInfoHTML)
		if result.Info.Seeds != 42 || !result.Info.Personalized {
			b.Fatalf("info=%+v", result.Info)
		}
	}
}
