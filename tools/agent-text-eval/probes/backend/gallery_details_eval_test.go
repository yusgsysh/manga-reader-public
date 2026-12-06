package exhentai

import (
	"strings"
	"testing"
)

// Hidden ablation probe. Not part of the repository under test.
func TestEvalProbeWithoutTbody(t *testing.T) {
	page := strings.ReplaceAll(detailsHTML(3), "<tbody>", "")
	page = strings.ReplaceAll(page, "</tbody>", "")

	detail, class := parseGalleryDetail("https://e-hentai.org/g/123456/abcdef1234/", []byte(page))
	if class != detailOK {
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

func TestEvalProbeSingularCounts(t *testing.T) {
	page := strings.ReplaceAll(detailsHTML(1), "24 pages", "1 page")
	page = strings.ReplaceAll(page, "99 times", "1 time")

	detail, class := parseGalleryDetail("https://e-hentai.org/g/1/tok/", []byte(page))
	if class != detailOK {
		t.Fatalf("class = %d, want detailOK", class)
	}
	if detail.Length != 1 {
		t.Errorf("Length = %d, want 1", detail.Length)
	}
	if detail.Favorited != 1 {
		t.Errorf("Favorited = %d, want 1", detail.Favorited)
	}
}
