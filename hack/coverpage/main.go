// Command coverpage summarizes what each test tier covered: it prints a
// Markdown table per package and writes index.html, a page that links each
// file to its annotated source in cover.html.
//
// Usage: coverpage DIR [COMMIT]
//
// DIR holds unit.out, kernel.out, e2e.out and cover.out (all tiers merged),
// as hack/cover-report.sh writes them, and cover.html from go tool cover.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const module = "github.com/sugarraysam/gpuzap"

var tiers = [...]string{"unit", "kernel", "e2e", "cover"}

const (
	nTiers = len(tiers)
	all    = nTiers - 1
)

//go:embed index.html.tmpl
var indexHTML string

func main() {
	if len(os.Args) < 2 || len(os.Args) > 3 {
		fmt.Fprintln(os.Stderr, "usage: coverpage DIR [COMMIT]")
		os.Exit(2)
	}
	commit := ""
	if len(os.Args) == 3 {
		commit = os.Args[2]
	}
	if err := run(os.Args[1], commit, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "coverpage:", err)
		os.Exit(1)
	}
}

func run(dir, commit string, md io.Writer) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var profiles [nTiers]io.Reader
	for i, t := range tiers {
		b, err := root.ReadFile(t + ".out")
		if err != nil {
			return err
		}
		profiles[i] = bytes.NewReader(b)
	}
	r, err := summarize(profiles)
	if err != nil {
		return err
	}
	r.Commit = commit
	r.Date = time.Now().UTC().Format("2006-01-02 15:04 UTC")

	html, err := root.ReadFile("cover.html")
	if err != nil {
		return err
	}
	r.link(html)
	var page bytes.Buffer
	if err := template.Must(template.New("index").Parse(indexHTML)).Execute(&page, r); err != nil {
		return err
	}
	if err := root.WriteFile("cover.html", backLink(html), 0o644); err != nil {
		return err
	}
	if err := root.WriteFile("index.html", page.Bytes(), 0o644); err != nil {
		return err
	}
	return r.markdown(md)
}

// counts are statements, and statements covered per tier.
type counts struct {
	Stmts int
	Hit   [nTiers]int
}

func (c *counts) add(o counts) {
	c.Stmts += o.Stmts
	for i := range c.Hit {
		c.Hit[i] += o.Hit[i]
	}
}

func (c counts) Pct(tier int) float64 {
	if c.Stmts == 0 {
		return 0
	}
	return 100 * float64(c.Hit[tier]) / float64(c.Stmts)
}

func (c counts) Unit() float64   { return c.Pct(0) }
func (c counts) Kernel() float64 { return c.Pct(1) }
func (c counts) E2E() float64    { return c.Pct(2) }
func (c counts) All() float64    { return c.Pct(all) }

// Level buckets the merged coverage for the page's colours.
func (c counts) Level() string {
	switch p := c.All(); {
	case p >= 80:
		return "hi"
	case p >= 60:
		return "mid"
	default:
		return "lo"
	}
}

type file struct {
	counts
	Name, Anchor string
}

func (f *file) Base() string { return path.Base(f.Name) }

type pkg struct {
	counts
	Name  string
	Files []*file
}

type report struct {
	Total        counts
	Packages     []*pkg
	Commit, Date string
}

type block struct {
	stmts int
	hit   bool
}

// summarize reads one coverage profile per tier, the last one all tiers
// merged. A block repeated in a profile (one per test binary) counts once.
func summarize(profiles [nTiers]io.Reader) (*report, error) {
	var blocks [nTiers]map[string]block
	for i, p := range profiles {
		b, err := parse(p)
		if err != nil {
			return nil, fmt.Errorf("%s.out: %w", tiers[i], err)
		}
		blocks[i] = b
	}
	files := map[string]*file{}
	for key, b := range blocks[all] {
		name := key[:strings.LastIndexByte(key, ':')]
		f := files[name]
		if f == nil {
			f = &file{Name: name}
			files[name] = f
		}
		f.Stmts += b.stmts
		for i := range tiers {
			if blocks[i][key].hit {
				f.Hit[i] += b.stmts
			}
		}
	}
	pkgs := map[string]*pkg{}
	r := &report{}
	for _, f := range files {
		name := cmp.Or(strings.TrimPrefix(strings.TrimPrefix(path.Dir(f.Name), module), "/"), ".")
		p := pkgs[name]
		if p == nil {
			p = &pkg{Name: name}
			pkgs[name] = p
			r.Packages = append(r.Packages, p)
		}
		p.Files = append(p.Files, f)
		p.add(f.counts)
		r.Total.add(f.counts)
	}
	slices.SortFunc(r.Packages, func(a, b *pkg) int { return strings.Compare(a.Name, b.Name) })
	for _, p := range r.Packages {
		slices.SortFunc(p.Files, func(a, b *file) int { return strings.Compare(a.Name, b.Name) })
	}
	return r, nil
}

func parse(r io.Reader) (map[string]block, error) {
	blocks := map[string]block{}
	s := bufio.NewScanner(r)
	for s.Scan() {
		line := s.Text()
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 || !strings.Contains(f[0], ":") {
			return nil, fmt.Errorf("bad line %q", line)
		}
		stmts, err1 := strconv.Atoi(f[1])
		count, err2 := strconv.Atoi(f[2])
		if err := errors.Join(err1, err2); err != nil {
			return nil, fmt.Errorf("bad line %q: %w", line, err)
		}
		b := blocks[f[0]]
		b.stmts = stmts
		b.hit = b.hit || count > 0
		blocks[f[0]] = b
	}
	return blocks, s.Err()
}

var option = regexp.MustCompile(`<option value="(file\d+)">(\S+) \(`)

// link points each file at its page in cover.html, which go tool cover
// selects from the URL's fragment.
func (r *report) link(html []byte) {
	anchors := map[string]string{}
	for _, m := range option.FindAllSubmatch(html, -1) {
		anchors[string(m[2])] = string(m[1])
	}
	for _, p := range r.Packages {
		for _, f := range p.Files {
			f.Anchor = anchors[f.Name]
		}
	}
}

func backLink(html []byte) []byte {
	const nav = `<div id="nav">`
	if bytes.Contains(html, []byte(`href="index.html"`)) {
		return html
	}
	return bytes.Replace(html, []byte(nav),
		[]byte(nav+`<a href="index.html" style="color: rgb(160,160,160); margin-right: 10px">&larr; summary</a>`), 1)
}

func (r *report) markdown(w io.Writer) error {
	var b strings.Builder
	b.WriteString("| Package | Statements | Unit | Kernel | E2E | All |\n|---|---:|---:|---:|---:|---:|\n")
	row := func(name string, c counts) {
		fmt.Fprintf(&b, "| %s | %d | %s | %s | %s | **%s** |\n", name, c.Stmts, pct(c, 0), pct(c, 1), pct(c, 2), pct(c, all))
	}
	for _, p := range r.Packages {
		row("`"+p.Name+"`", p.counts)
	}
	row("**Total**", r.Total)
	_, err := io.WriteString(w, b.String())
	return err
}

func pct(c counts, tier int) string {
	if c.Stmts == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", c.Pct(tier))
}
