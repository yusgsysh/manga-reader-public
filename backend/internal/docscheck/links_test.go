package docscheck

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var linkPattern = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)

// TestRelativeLinksResolve keeps the small set of surviving docs navigable.
// Removing a document without updating its inbound links now fails CI, so the
// docs index cannot rot into a list of dead pages.
func TestRelativeLinksResolve(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var broken []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range linkPattern.FindAllStringSubmatch(string(data), -1) {
			link := m[1]
			if strings.HasPrefix(link, "#") ||
				strings.HasPrefix(link, "http://") ||
				strings.HasPrefix(link, "https://") ||
				strings.HasPrefix(link, "mailto:") {
				continue
			}
			if i := strings.IndexAny(link, "#?"); i >= 0 {
				link = link[:i]
			}
			if link == "" {
				continue
			}
			if decoded, err := url.PathUnescape(link); err == nil {
				link = decoded
			}
			target := link
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(path), link)
			}
			if _, err := os.Stat(target); err != nil {
				rel, _ := filepath.Rel(root, path)
				broken = append(broken, rel+" -> "+link)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(broken)
	if len(broken) > 0 {
		t.Fatalf("broken relative links:\n  %s", strings.Join(broken, "\n  "))
	}
}
