package web

import (
	"bytes"
	"html"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// chatMarkdown renders the agent's messages: GitHub-flavored Markdown, with
// single newlines kept as line breaks the way chat products show them.
//
// The agent's text is untrusted. goldmark is left in its safe mode, so raw
// HTML is dropped rather than passed through and dangerous link schemes such
// as javascript: are blanked; links open in a new tab without an opener.
var chatMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(externalLinks{}, 100))),
	goldmark.WithRendererOptions(gmhtml.WithHardWraps()),
)

// renderMarkdown returns the HTML for an agent's message. Should rendering
// fail, it falls back to the escaped text as one paragraph.
func renderMarkdown(source string) string {
	var out bytes.Buffer
	if err := chatMarkdown.Convert([]byte(source), &out); err != nil {
		return "<p>" + html.EscapeString(source) + "</p>"
	}
	return out.String()
}

// externalLinks opens every link in a new tab, without giving the page it
// opens a handle on this one.
type externalLinks struct{}

func (externalLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindAutoLink:
			n.SetAttributeString("target", "_blank")
			n.SetAttributeString("rel", "noopener noreferrer")
		}
		return ast.WalkContinue, nil
	})
}
