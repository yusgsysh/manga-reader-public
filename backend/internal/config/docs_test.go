package config

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Environment variables provided by the Go runtime / container, not by this
// application's config loader.
var runtimeEnv = map[string]bool{
	"HTTP_PROXY":  true,
	"HTTPS_PROXY": true,
	"NO_PROXY":    true,
}

var envReadPattern = regexp.MustCompile(`(?:getEnv|parseBoolEnv|os\.Getenv|os\.LookupEnv)\("([A-Z][A-Z0-9_]*)"`)

// TestEnvExampleIsTheSingleSourceOfTruth fails when the configuration code and
// .env.example drift. This replaces the environment-variable table that used to
// live in README.md: the example file is the only list an operator or agent
// needs to read.
func TestEnvExampleIsTheSingleSourceOfTruth(t *testing.T) {
	codeEnv := map[string]bool{}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "ent", "vendor", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// cmd/ contains standalone debug CLIs with their own local variables.
		if strings.Contains(filepath.ToSlash(path), "/cmd/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range envReadPattern.FindAllStringSubmatch(string(data), -1) {
			codeEnv[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	example, err := os.ReadFile(filepath.Join("..", "..", "..", ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	docEnv := map[string]bool{}
	keyPattern := regexp.MustCompile(`(?m)^#?\s*([A-Z][A-Z0-9_]*)=`)
	for _, m := range keyPattern.FindAllStringSubmatch(string(example), -1) {
		docEnv[m[1]] = true
	}

	var undocumented, unused []string
	for name := range codeEnv {
		if !docEnv[name] && !runtimeEnv[name] {
			undocumented = append(undocumented, name)
		}
	}
	for name := range docEnv {
		if !codeEnv[name] && !runtimeEnv[name] {
			unused = append(unused, name)
		}
	}
	sort.Strings(undocumented)
	sort.Strings(unused)
	if len(undocumented) > 0 {
		t.Errorf("env vars read by code but missing from .env.example: %v", undocumented)
	}
	if len(unused) > 0 {
		t.Errorf(".env.example documents env vars that no code reads: %v", unused)
	}
}
