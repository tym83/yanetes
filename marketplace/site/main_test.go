package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func everything(string) bool { return true }
func nothing(string) bool    { return false }

func TestResolve(t *testing.T) {
	for _, c := range []struct{ from, link, want string }{
		{"README.md", "docs/SERVICES.md", "services.html"},
		{"README.md", "docs/ROADMAP.md#next", "roadmap.html#next"},
		{"docs/SERVICES.md", "../README.md", "index.html"},
		{"README.md", "LICENSE", repository + "LICENSE"},
		{"README.md", "https://example.org/a.md", "https://example.org/a.md"},
		{"README.md", "#license", "#license"},
	} {
		if got, err := resolve(c.from, c.link, everything); err != nil || got != c.want {
			t.Errorf("%s in %s: %q, %v; want %q", c.link, c.from, got, err, c.want)
		}
	}
	if _, err := resolve("README.md", "gone.txt", nothing); err == nil {
		t.Error("a link to a missing file was accepted")
	}
}

func TestAnchorsAreThoseOfGitHub(t *testing.T) {
	source := "# A\n\n## Housework, ceiling, `paygap` and walkhome\n\n## Same\n\n## Same\n\n[x](#same-1) [y](#gone)\n"
	p, err := render(document{Source: "README.md", Page: "index.html"}, []byte(source), everything)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"housework-ceiling-paygap-and-walkhome", "same", "same-1"} {
		if !p.anchors[id] {
			t.Errorf("no anchor %q in %v", id, p.anchors)
		}
	}
	if err := checkLinks([]page{p}); err == nil || !strings.Contains(err.Error(), "#gone") {
		t.Errorf("the broken link gave %v", err)
	}
}

func TestBuild(t *testing.T) {
	out := t.TempDir()
	if err := build("../..", out); err != nil {
		t.Fatal(err)
	}
	for _, d := range documents {
		b, err := os.ReadFile(filepath.Join(out, "handbook", d.Page))
		if err != nil {
			t.Error(err)
			continue
		}
		if strings.Contains(string(b), "raw HTML omitted") {
			t.Errorf("%s has HTML that does not reach the page", d.Source)
		}
	}
}
