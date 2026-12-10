package main

import (
	"path/filepath"
	"testing"
)

// A relative state directory, from the flag or from the environment it
// defaults to, resolves against the working directory once at startup.
func TestRelativeHomeIsMadeAbsolute(t *testing.T) {
	t.Setenv("QUECTO_HARNESS_HOME", "relative-home")
	f, err := parseFlags("quecto-harness", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := paths(f.home)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.Abs("relative-home")
	if p.Home != want || !filepath.IsAbs(p.Uploads) {
		t.Errorf("home = %q, uploads = %q, want both under %q", p.Home, p.Uploads, want)
	}
}
