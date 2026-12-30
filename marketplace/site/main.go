// Command site builds yanetes' handbook, the project's own documents as
// static pages, for the catalog's handbook image and for GitHub Pages.
//
//	go run . -root <repository> -out <directory>
//
// A link to another document leads to its page, a link to any other file to
// GitHub. A link that leads nowhere fails the build.
package main

import (
	"bytes"
	_ "embed"
	"flag"
	"fmt"
	"html/template"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const repository = "https://github.com/tym83/yanetes/blob/main/"

//go:embed page.html
var pageHTML string

//go:embed handbook.css
var css []byte

var layout = template.Must(template.New("page").Parse(pageHTML))

// document is a Markdown file of the repository and the page made of it.
type document struct {
	Source, Page, Title string
}

// documents are the handbook, in reading order.
var documents = []document{
	{"README.md", "index.html", "Яnetes"},
	{"INSTALL.md", "install.html", "Installing"},
	{"marketplace/repos/yanetes/packages/apps/yanetes/README.md", "cozystack.html", "In Cozystack"},
	{"docs/SERVICES.md", "services.html", "Services and ya"},
	{"docs/BENCHMARK.md", "benchmark.html", "Benchmark"},
	{"docs/ROADMAP.md", "roadmap.html", "Roadmap"},
	{"docs/HANDOFF.md", "handoff.html", "Architecture and handoff"},
}

type heading struct {
	Level    int
	ID, Text string
}

type page struct {
	document
	Documents []document
	Headings  []heading
	Body      template.HTML
	links     []string
	anchors   map[string]bool
}

func main() {
	root := flag.String("root", "../..", "the repository")
	out := flag.String("out", "", "where the site goes")
	flag.Parse()
	if *out == "" {
		log.Fatal("say where the site goes: -out <directory>")
	}
	if err := build(*root, *out); err != nil {
		log.Fatal(err)
	}
}

func build(root, out string) error {
	pages := make([]page, 0, len(documents))
	for _, d := range documents {
		source, err := os.ReadFile(filepath.Join(root, d.Source))
		if err != nil {
			return fmt.Errorf("read the handbook: %w", err)
		}
		p, err := render(d, source, func(file string) bool {
			_, err := os.Stat(filepath.Join(root, file))
			return err == nil
		})
		if err != nil {
			return err
		}
		pages = append(pages, p)
	}
	if err := checkLinks(pages); err != nil {
		return err
	}
	dir := filepath.Join(out, "handbook")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("make the site: %w", err)
	}
	for _, p := range pages {
		var b bytes.Buffer
		if err := layout.Execute(&b, p); err != nil {
			return fmt.Errorf("%s: %w", p.Page, err)
		}
		if err := write(filepath.Join(dir, p.Page), b.Bytes()); err != nil {
			return err
		}
	}
	if err := write(filepath.Join(dir, "handbook.css"), css); err != nil {
		return err
	}
	for from, to := range map[string]string{
		"marketplace/repos/yanetes/packages/apps/yanetes/logos/yanetes.svg": "handbook/logo.svg",
		"marketplace/site/index.html":                                       "index.html",
	} {
		if err := copyFile(filepath.Join(root, from), filepath.Join(out, to)); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	return write(to, b)
}

func write(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("make the site: %w", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("write the site: %w", err)
	}
	return nil
}

// ids gives headings the anchors GitHub gives them, so that links written
// for GitHub work here.
type ids struct{ used map[string]int }

var notInAnchor = regexp.MustCompile(`[^\p{L}\p{N}_\- ]`)

func (s *ids) Generate(value []byte, _ ast.NodeKind) []byte {
	id := strings.ReplaceAll(notInAnchor.ReplaceAllString(strings.ToLower(string(value)), ""), " ", "-")
	n := s.used[id]
	s.used[id]++
	if n > 0 {
		id = fmt.Sprintf("%s-%d", id, n)
	}
	return []byte(id)
}

func (s *ids) Put(value []byte) { s.used[string(value)]++ }

// render turns one document into a page. exists tells whether the repository
// has a file.
func render(d document, source []byte, exists func(string) bool) (page, error) {
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParserOptions(parser.WithAutoHeadingID()))
	context := parser.NewContext(parser.WithIDs(&ids{used: map[string]int{}}))
	tree := md.Parser().Parse(text.NewReader(source), parser.WithContext(context))
	p := page{document: d, Documents: documents, anchors: map[string]bool{}}
	err := ast.Walk(tree, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			id, _ := n.AttributeString("id")
			anchor, _ := id.([]byte)
			p.anchors[string(anchor)] = true
			if n.Level == 2 {
				p.Headings = append(p.Headings, heading{n.Level, string(anchor), plain(n, source)})
			}
		case *ast.Link:
			target, err := resolve(d.Source, string(n.Destination), exists)
			if err != nil {
				return ast.WalkStop, err
			}
			n.Destination = []byte(target)
			p.links = append(p.links, target)
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return p, fmt.Errorf("%s: %w", d.Source, err)
	}
	var body bytes.Buffer
	if err := md.Renderer().Render(&body, source, tree); err != nil {
		return p, fmt.Errorf("%s: %w", d.Source, err)
	}
	p.Body = template.HTML(body.String()) //nolint:gosec // our own documents; goldmark drops raw HTML
	return p, nil
}

func plain(n ast.Node, source []byte) string {
	var b strings.Builder
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			b.Write(t.Segment.Value(source))
			if t.SoftLineBreak() {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteString(plain(c, source))
	}
	return b.String()
}

// resolve rewrites a link of a document in the repository.
func resolve(from, link string, exists func(string) bool) (string, error) {
	if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") || strings.HasPrefix(link, "#") {
		return link, nil
	}
	file, anchor, _ := strings.Cut(link, "#")
	if anchor != "" {
		anchor = "#" + anchor
	}
	file = filepath.ToSlash(filepath.Join(filepath.Dir(from), file))
	for _, d := range documents {
		if d.Source == file || file == filepath.Dir(d.Source) && filepath.Base(d.Source) == "README.md" {
			return d.Page + anchor, nil
		}
	}
	if !exists(file) {
		return "", fmt.Errorf("the link %q leads to a file that is not there", link)
	}
	return repository + file + anchor, nil
}

func checkLinks(pages []page) error {
	anchors := map[string]map[string]bool{}
	for _, p := range pages {
		anchors[p.Page] = p.anchors
	}
	for _, p := range pages {
		for _, link := range p.links {
			file, anchor, found := strings.Cut(link, "#")
			if !found || strings.Contains(link, "://") {
				continue
			}
			if file == "" {
				file = p.Page
			}
			if !anchors[file][anchor] {
				return fmt.Errorf("%s: the link %q leads to a heading that is not there", p.Source, link)
			}
		}
	}
	return nil
}
