package handler

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var routePattern = regexp.MustCompile(`\.(GET|POST|PUT|PATCH|DELETE|HEAD)\("([^"]+)"`)

// TestEveryRegisteredRouteIsDocumented makes backend/API.md accountable to the
// router instead of the other way around. Add a route without documenting it
// and CI fails; the prose no longer needs a hand-maintained route list.
func TestEveryRegisteredRouteIsDocumented(t *testing.T) {
	sources := []string{
		"server.go",
		filepath.Join("..", "auth", "service.go"),
		filepath.Join("..", "sync", "service.go"),
		filepath.Join("..", "..", "main.go"),
	}
	routes := map[string]bool{}
	for _, name := range sources {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, m := range routePattern.FindAllStringSubmatch(string(data), -1) {
			routes[m[1]+" "+m[2]] = true
		}
	}
	if len(routes) < 50 {
		t.Fatalf("only %d routes found; the scanner probably missed a registration file", len(routes))
	}

	doc, err := os.ReadFile(filepath.Join("..", "..", "API.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	var missing []string
	for route := range routes {
		path := route[strings.IndexByte(route, ' ')+1:]
		if !strings.Contains(text, path) {
			missing = append(missing, route)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("routes missing from backend/API.md:\n  %s", strings.Join(missing, "\n  "))
	}
}
