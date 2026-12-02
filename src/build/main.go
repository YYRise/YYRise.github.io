// Command build renders src/content/**/*.md into static HTML at the repository root.
//
//	cd src && GOWORK=off go run ./build
package main

import (
	"bytes"
	"fmt"
	"html/template"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type page struct {
	Section string // "", "mcp", "mpc"
	Slug    string // file name without extension
	Title   string
	Body    template.HTML
	Root    string // relative path back to the site root
	Nav     []navItem
	Prev    *navItem
	Next    *navItem
	Mermaid bool
	TOC     template.HTML // <ol> of h2/h3 links; empty when the page has fewer than 2 headings
	TOCBox  template.HTML // collapsed <details> version shown on narrower screens
}

type tocItem struct {
	Title, ID string
	Level     int
}

// headingIDs generates readable, page-unique heading ids. goldmark's default
// generator drops every non-ASCII character, which turns Chinese headings into
// empty ids. This one keeps letters and digits of any script, turns spaces into
// "-", drops other punctuation, and appends -1, -2 ... to duplicates.
type headingIDs struct{ used map[string]bool }

func newHeadingIDs() *headingIDs { return &headingIDs{used: map[string]bool{}} }

func (h *headingIDs) Generate(value []byte, _ ast.NodeKind) []byte {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(string(value)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			dash = false
		case unicode.IsSpace(r) || r == '-' || r == '_':
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "section"
	}
	id := base
	for n := 1; h.used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	h.used[id] = true
	return []byte(id)
}

func (h *headingIDs) Put(value []byte) { h.used[string(value)] = true }

var tocTmpl = template.Must(template.New("toc").Parse(`<ol>{{range .}}
<li class="l{{.Level}}"><a href="#{{.ID}}">{{.Title}}</a></li>{{end}}
</ol>`))

type navItem struct {
	Title, Href string
	Current     bool
}

var sectionNames = map[string]string{"mcp": "MCP 入门课程", "mpc": "MPC 学习资料", "crypto": "密码学笔记"}

// codeLangNames maps fenced-code languages to the label shown on the folded block.
// Blocks with one of these languages render collapsed; untagged blocks (formulas,
// program output, ASCII diagrams) stay expanded.
var codeLangNames = map[string]string{
	"go": "Go", "bash": "Shell", "sh": "Shell", "json": "JSON", "yaml": "YAML",
	"dockerfile": "Dockerfile", "python": "Python", "js": "JavaScript", "ts": "TypeScript", "sql": "SQL",
}

// codeFolder wraps highlighted code blocks in a collapsed <details>. The highlighting
// wrapper does not see the source, so line counts are collected from the AST first
// and consumed in document order while rendering.
type codeFolder struct{ lines []int }

func (f *codeFolder) collect(doc ast.Node, src []byte) {
	f.lines = f.lines[:0]
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if b, ok := n.(*ast.FencedCodeBlock); ok && entering {
			if _, ok := codeLangNames[string(b.Language(src))]; ok {
				f.lines = append(f.lines, b.Lines().Len())
			}
		}
		return ast.WalkContinue, nil
	})
}

func (f *codeFolder) wrap(w util.BufWriter, c highlighting.CodeBlockContext, entering bool) {
	lang, _ := c.Language()
	name, fold := codeLangNames[string(lang)]
	if !c.Highlighted() {
		// The wrapper replaces the plain <pre><code> output, so write it ourselves.
		if entering {
			_, _ = w.WriteString("<pre><code")
			if len(lang) > 0 {
				_, _ = w.WriteString(` class="language-` + template.HTMLEscapeString(string(lang)) + `"`)
			}
			_ = w.WriteByte('>')
		} else {
			_, _ = w.WriteString("</code></pre>\n")
		}
		return
	}
	if !fold {
		return
	}
	if !entering {
		_, _ = w.WriteString("</details>\n")
		return
	}
	label := name + " 代码"
	if len(f.lines) > 0 {
		label += fmt.Sprintf(" · %d 行", f.lines[0])
		f.lines = f.lines[1:]
	}
	_, _ = w.WriteString(`<details class="code"><summary>` + label + "</summary>\n")
}

var (
	titleRe   = regexp.MustCompile(`(?m)^# (.+)$`)
	mermaidRe = regexp.MustCompile("(?s)```mermaid\n(.*?)```")
	mdLinkRe  = regexp.MustCompile(`\]\(([^)#:]+)\.md(#[^)]*)?\)`)
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-css" {
		if err := writeChromaCSS("../assets/chroma.css"); err != nil {
			log.Fatal(err)
		}
		return
	}
	folder := &codeFolder{}
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, highlighting.NewHighlighting(
			highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
			highlighting.WithWrapperRenderer(folder.wrap),
		)),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
		goldmark.WithRendererOptions(html.WithUnsafe()),
	)

	files, err := filepath.Glob("content/*/*.md")
	if err != nil {
		log.Fatal(err)
	}
	root, _ := filepath.Glob("content/*.md")
	files = append(files, root...)
	// Within a section index.md comes first, then the rest by file name.
	sort.Slice(files, func(i, j int) bool {
		di, dj := filepath.Dir(files[i]), filepath.Dir(files[j])
		if di != dj {
			return di < dj
		}
		ii, ij := filepath.Base(files[i]) == "index.md", filepath.Base(files[j]) == "index.md"
		if ii != ij {
			return ii
		}
		return files[i] < files[j]
	})

	var pages []*page
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		p := &page{Slug: strings.TrimSuffix(filepath.Base(f), ".md")}
		if dir := filepath.Base(filepath.Dir(f)); dir != "content" {
			p.Section, p.Root = dir, "../"
		}
		if m := titleRe.FindSubmatch(src); m != nil {
			p.Title = string(m[1])
		}
		// Mermaid blocks become <pre class="mermaid"> and are drawn in the browser.
		if mermaidRe.Match(src) {
			p.Mermaid = true
			src = mermaidRe.ReplaceAllFunc(src, func(b []byte) []byte {
				code := mermaidRe.FindSubmatch(b)[1]
				return []byte("<pre class=\"mermaid\">\n" + template.HTMLEscapeString(string(code)) + "</pre>\n")
			})
		}
		src = mdLinkRe.ReplaceAll(src, []byte("]($1.html$2)"))
		ctx := parser.NewContext(parser.WithIDs(newHeadingIDs()))
		doc := md.Parser().Parse(text.NewReader(src), parser.WithContext(ctx))
		var toc []tocItem
		_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if h, ok := n.(*ast.Heading); ok && entering && (h.Level == 2 || h.Level == 3) {
				if id, ok := h.AttributeString("id"); ok {
					toc = append(toc, tocItem{Title: string(h.Text(src)), ID: string(id.([]byte)), Level: h.Level})
				}
			}
			return ast.WalkContinue, nil
		})
		folder.collect(doc, src)
		var buf bytes.Buffer
		if err := md.Renderer().Render(&buf, src, doc); err != nil {
			log.Fatalf("%s: %v", f, err)
		}
		p.Body = template.HTML(buf.String())
		if len(toc) >= 2 {
			var tb bytes.Buffer
			if err := tocTmpl.Execute(&tb, toc); err != nil {
				log.Fatal(err)
			}
			p.TOC = template.HTML(tb.String())
			box := `<details class="toc-inline"><summary>本页目录</summary>` + tb.String() + `</details>`
			if i := strings.Index(buf.String(), "</h1>"); i >= 0 {
				i += len("</h1>")
				p.Body = template.HTML(buf.String()[:i] + "\n" + box + buf.String()[i:])
			}
		}
		pages = append(pages, p)
	}

	// Sidebar and prev/next links within each section, in file-name order.
	bySection := map[string][]*page{}
	for _, p := range pages {
		bySection[p.Section] = append(bySection[p.Section], p)
	}
	for sec, ps := range bySection {
		if sec == "" {
			continue
		}
		for i, p := range ps {
			for _, q := range ps {
				p.Nav = append(p.Nav, navItem{Title: q.Title, Href: q.Slug + ".html", Current: q == p})
			}
			if i > 0 {
				p.Prev = &navItem{Title: ps[i-1].Title, Href: ps[i-1].Slug + ".html"}
			}
			if i < len(ps)-1 {
				p.Next = &navItem{Title: ps[i+1].Title, Href: ps[i+1].Slug + ".html"}
			}
		}
	}

	tmpl := template.Must(template.New("page").Funcs(template.FuncMap{
		"sectionName": func(s string) string { return sectionNames[s] },
	}).Parse(layout))
	out := ".."
	for _, p := range pages {
		dir := filepath.Join(out, p.Section)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Fatal(err)
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, p); err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p.Slug+".html"), buf.Bytes(), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("built %d pages\n", len(pages))
}

const layout = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · 学习笔记</title>
<link rel="stylesheet" href="{{.Root}}assets/style.css">
<link rel="stylesheet" href="{{.Root}}assets/chroma.css">
</head>
<body>
<header class="top">
  <a class="brand" href="{{.Root}}index.html">学习笔记</a>
  <nav>
    <a href="{{.Root}}mcp/index.html"{{if eq .Section "mcp"}} class="on"{{end}}>MCP 课程</a>
    <a href="{{.Root}}mpc/index.html"{{if eq .Section "mpc"}} class="on"{{end}}>MPC 资料</a>
    <a href="{{.Root}}crypto/index.html"{{if eq .Section "crypto"}} class="on"{{end}}>密码学笔记</a>
  </nav>
</header>
<div class="wrap{{if not .Nav}} single{{end}}{{if .TOC}} has-toc{{end}}">
{{if .Nav}}<aside>
  <details open>
    <summary>{{sectionName .Section}}</summary>
    <ol>{{range .Nav}}
      <li><a href="{{.Href}}"{{if .Current}} class="on" aria-current="page"{{end}}>{{.Title}}</a></li>{{end}}
    </ol>
  </details>
</aside>{{end}}
<main>
<article>
{{.Body}}
</article>
{{if or .Prev .Next}}<nav class="pager">
  {{if .Prev}}<a class="prev" href="{{.Prev.Href}}"><span>上一篇</span>{{.Prev.Title}}</a>{{else}}<span></span>{{end}}
  {{if .Next}}<a class="next" href="{{.Next.Href}}"><span>下一篇</span>{{.Next.Title}}</a>{{end}}
</nav>{{end}}
</main>
{{if .TOC}}<nav class="toc" aria-label="本页目录">
  <p class="toc-title">本页目录</p>
  {{.TOC}}
</nav>{{end}}
</div>
<footer class="foot">© 2026 <a href="https://github.com/YYRise">YYRise</a></footer>
{{if .TOC}}<script>
(function () {
  var links = document.querySelectorAll("nav.toc a");
  if (!links.length || !("IntersectionObserver" in window)) return;
  var heads = [];
  links.forEach(function (a) {
    var h = document.getElementById(decodeURIComponent(a.getAttribute("href").slice(1)));
    if (h) heads.push({ h: h, a: a });
  });
  function update() {
    var cur = heads[0];
    heads.forEach(function (x) { if (x.h.getBoundingClientRect().top <= 80) cur = x; });
    heads.forEach(function (x) {
      var on = x === cur;
      x.a.classList.toggle("on", on);
      if (on) x.a.setAttribute("aria-current", "true"); else x.a.removeAttribute("aria-current");
    });
  }
  var io = new IntersectionObserver(update, { rootMargin: "0px 0px -75% 0px" });
  heads.forEach(function (x) { io.observe(x.h); });
  update();
})();
</script>{{end}}
{{if .Mermaid}}<script type="module">
import mermaid from "https://cdn.jsdelivr.net/npm/mermaid@11.4.1/dist/mermaid.esm.min.mjs";
const dark = matchMedia("(prefers-color-scheme: dark)").matches;
mermaid.initialize({ startOnLoad: true, theme: dark ? "dark" : "neutral" });
</script>{{end}}
</body>
</html>
`

// writeChromaCSS generates the syntax-highlighting stylesheet:
// the github style for light mode and github-dark for dark mode. Each sits in its own
// media query so light-only token rules (e.g. bold black operators) never leak into dark mode.
//
//	cd src && GOWORK=off go run ./build -css
func writeChromaCSS(path string) error {
	f := chromahtml.New(chromahtml.WithClasses(true))
	var buf bytes.Buffer
	buf.WriteString("/* generated by: cd src && go run ./build -css */\n")
	buf.WriteString("@media not (prefers-color-scheme: dark) {\n")
	if err := f.WriteCSS(&buf, styles.Get("github")); err != nil {
		return err
	}
	buf.WriteString("}\n")
	buf.WriteString("@media (prefers-color-scheme: dark) {\n")
	if err := f.WriteCSS(&buf, styles.Get("github-dark")); err != nil {
		return err
	}
	buf.WriteString("@media (prefers-color-scheme: dark) {\n")
	if err := f.WriteCSS(&buf, styles.Get("github-dark")); err != nil {
		return err
	}
	buf.WriteString("}\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
