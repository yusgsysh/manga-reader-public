package exhentai

import (
	"testing"
)

func TestParseGalleryTorrentsFields(t *testing.T) {
	data := []byte(`<html><body><div id="torrentinfo"><form>
<div><input type="hidden" name="gtid" value="42" />
<table>
<tr><td><span>Posted:</span> 2026-10-02 06:30</td><td><span>Size:</span> 42.13 MiB</td>
<td><span>Seeds:</span> 8</td><td><span>Peers:</span> 4</td><td><span>Downloads:</span> 12</td></tr>
<tr><td><span>Uploader:</span> someone</td></tr>
<tr><td><a href="https://exhentai.org/torrent/42/a.torrent">  Test Name.torrent  </a></td></tr>
</table></div></form></div></body></html>`)
	torrents := parseGalleryTorrents(data)
	if len(torrents) != 1 {
		t.Fatalf("torrents = %d, want 1", len(torrents))
	}
	got := torrents[0]
	if got.GTID != "42" || got.Posted != "2026-10-02 06:30" || got.Size != "42.13 MiB" {
		t.Errorf("identity/metadata = %+v", got)
	}
	if got.Seeds != 8 || got.Peers != 4 || got.Downloads != 12 || got.Uploader != "someone" {
		t.Errorf("counts/uploader = %+v", got)
	}
	if got.Name != "Test Name.torrent" || got.DownloadURL != "https://exhentai.org/torrent/42/a.torrent" {
		t.Errorf("link = %+v", got)
	}
}

func TestParseGalleryTorrentsSkipsBlocksWithoutGTID(t *testing.T) {
	data := []byte(`<html><body><div id="torrentinfo"><form>
<div><table><tr><td>no id</td></tr></table></div>
<div><input name="gtid" value="7" /><a href="/torrent/7/b.torrent">b</a></div>
</form></div></body></html>`)
	torrents := parseGalleryTorrents(data)
	if len(torrents) != 1 || torrents[0].GTID != "7" {
		t.Fatalf("torrents = %+v, want only gtid 7", torrents)
	}
}

func TestParseGalleryTorrentInfoFields(t *testing.T) {
	data := []byte(`<html><body><table id="ett">
<tr><td>Posted</td><td>2026-10-02 06:30</td><td>Seeds</td><td>9</td></tr>
<tr><td>Uploader</td><td>someone</td><td>DLers</td><td>5</td></tr>
<tr><td>Size</td><td>42.13 MiB</td><td>Completes</td><td>12</td></tr>
</table>
<div id="etd"> A comment. </div>
<a href="https://exhentai.org/torrent/1/personal.torrent">Personalized Torrent</a>
<a href="https://exhentai.org/torrent/1/redistributable.torrent">Redistributable Torrent</a>
</body></html>`)
	got := parseGalleryTorrentInfo(data)
	if got.Info.Posted != "2026-10-02 06:30" || got.Info.Seeds != 9 || got.Info.Uploader != "someone" {
		t.Errorf("info = %+v", got.Info)
	}
	if got.Info.Dlers != 5 || got.Info.Size != "42.13 MiB" || got.Info.Completes != 12 {
		t.Errorf("info counts = %+v", got.Info)
	}
	if got.Info.Comments != "A comment." || !got.Info.Personalized {
		t.Errorf("comments/personalized = %+v", got.Info)
	}
	if got.PersonalizedURL == "" || got.RedistributableURL == "" {
		t.Errorf("urls = %+v", got)
	}
}
