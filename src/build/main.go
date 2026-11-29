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

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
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
}

type navItem struct {
	Title, Href string
	Current     bool
}

var sectionNames = map[string]string{"mcp": "MCP 入门课程", "mpc": "MPC 学习资料"}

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
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, highlighting.NewHighlighting(
			highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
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
		var buf bytes.Buffer
		if err := md.Convert(src, &buf); err != nil {
			log.Fatalf("%s: %v", f, err)
		}
		p.Body = template.HTML(buf.String())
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
  </nav>
</header>
<div class="wrap{{if not .Nav}} single{{end}}">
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
</div>
<footer class="foot">© 2026 <a href="https://github.com/YYRise">YYRise</a></footer>
{{if .Mermaid}}<script type="module">
import mermaid from "https://cdn.jsdelivr.net/npm/mermaid@11.4.1/dist/mermaid.esm.min.mjs";
const dark = matchMedia("(prefers-color-scheme: dark)").matches;
mermaid.initialize({ startOnLoad: true, theme: dark ? "dark" : "neutral" });
</script>{{end}}
</body>
</html>
`

// writeChromaCSS generates the syntax-highlighting stylesheet:
// the github style for light mode and github-dark inside a prefers-color-scheme media query.
//
//	cd src && GOWORK=off go run ./build -css
func writeChromaCSS(path string) error {
	f := chromahtml.New(chromahtml.WithClasses(true))
	var buf bytes.Buffer
	buf.WriteString("/* generated by: cd src && go run ./build -css */\n")
	if err := f.WriteCSS(&buf, styles.Get("github")); err != nil {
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
