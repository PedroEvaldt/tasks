package web

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// md renders the Markdown that people and Claude write in descriptions and
// notes. It is safe for untrusted text: raw HTML is shown as escaped text
// (escapedHTML), goldmark neutralises javascript:/data: links unless
// WithUnsafe is set (it is not), and the page's CSP blocks inline script on
// top of that.
var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(externalLinks{}, 100))),
	goldmark.WithRendererOptions(
		// A line break typed in the textarea is a line break on the page.
		html.WithHardWraps(),
		// In goldmark the lower number wins: this one beats the stock HTML
		// renderer (priority 1000) for raw HTML nodes.
		renderer.WithNodeRenderers(util.Prioritized(escapedHTML{}, 100)),
	),
)

// escapedHTML shows raw HTML as text instead of dropping it, so a
// placeholder such as "<MAC>" or "<TEMA>" in a note stays visible. Nothing
// written by a user or by Claude is ever emitted as markup.
type escapedHTML struct{}

func (escapedHTML) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindRawHTML, renderEscapedInline)
	reg.Register(ast.KindHTMLBlock, renderEscapedBlock)
}

func renderEscapedInline(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		n := node.(*ast.RawHTML)
		for i := range n.Segments.Len() {
			seg := n.Segments.At(i)
			_, _ = w.WriteString(template.HTMLEscapeString(string(seg.Value(source))))
		}
	}
	return ast.WalkSkipChildren, nil
}

func renderEscapedBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.HTMLBlock)
	var b strings.Builder
	for i := range n.Lines().Len() {
		line := n.Lines().At(i)
		b.Write(line.Value(source))
	}
	if n.HasClosure() {
		b.Write(n.ClosureLine.Value(source))
	}
	text := template.HTMLEscapeString(strings.TrimRight(b.String(), "\n"))
	_, _ = w.WriteString("<p>" + strings.ReplaceAll(text, "\n", "<br>\n") + "</p>\n")
	return ast.WalkContinue, nil
}

// externalLinks opens every link in a new tab, so following a link from a
// note never leaves the track page.
type externalLinks struct{}

func (externalLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.(type) {
		case *ast.Link, *ast.AutoLink:
			n.SetAttributeString("target", []byte("_blank"))
			n.SetAttributeString("rel", []byte("noopener noreferrer"))
		}
		return ast.WalkContinue, nil
	})
}

// markdown renders s as HTML.
func markdown(s string) template.HTML {
	var buf bytes.Buffer
	if err := md.Convert([]byte(s), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(s)) //nolint:gosec // escaped
	}
	return template.HTML(buf.String()) //nolint:gosec // goldmark output without raw HTML or dangerous links
}

// legacyClaudeNote matches the prefix notes appended by Claude used before
// they became Markdown headings ("05/12/2026 (Claude): text").
var legacyClaudeNote = regexp.MustCompile(`(?m)^(\d{2}/\d{2}/\d{4}) \(Claude\): `)

// notesMarkdown renders step notes, showing old-style Claude entries with the
// same heading as new ones.
func notesMarkdown(s string) template.HTML {
	return markdown(legacyClaudeNote.ReplaceAllString(s, "### $1 · Claude\n\n"))
}
