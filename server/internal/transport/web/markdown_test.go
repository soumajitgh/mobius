package web

import (
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/session"
)

func TestRenderMarkdown(t *testing.T) {
	got := renderMarkdown("# Done\n\nFixed `README.md`:\n- one\n- two\n\nline one\nline two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n[docs](https://example.com) and https://example.org")
	for _, want := range []string{
		"<h1>Done</h1>",
		"<code>README.md</code>",
		"<li>one</li>",
		"line one<br>\nline two",
		"<table>",
		`<a href="https://example.com" target="_blank" rel="noopener noreferrer">docs</a>`,
		`<a href="https://example.org" target="_blank" rel="noopener noreferrer">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered Markdown lacks %q:\n%s", want, got)
		}
	}
}

func TestRenderMarkdownDropsUnsafeContent(t *testing.T) {
	got := renderMarkdown("<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[click](javascript:alert(1))")
	for _, bad := range []string{"<script", "<img", "onerror", "javascript:"} {
		if strings.Contains(got, bad) {
			t.Errorf("rendered Markdown kept %q:\n%s", bad, got)
		}
	}
}

func TestToolTitleNamesTheFile(t *testing.T) {
	read := toolView(session.ToolCall{Title: "read", Kind: session.ToolRead, Status: session.ToolCompleted, Locations: []string{"README.md"}})
	if read.Title != "README.md" || len(read.Locations) != 0 {
		t.Fatalf("read shows %q with locations %v, want the file once", read.Title, read.Locations)
	}
	edit := toolView(session.ToolCall{Title: "edit", Kind: session.ToolEdit, Status: session.ToolCompleted,
		Content: []session.ToolContent{{Type: session.ContentDiff, Path: "a.go", OldText: "a\nb\n", NewText: "a\nc\nd\n"}}})
	if edit.Title != "a.go" || edit.Added != 2 || edit.Removed != 1 {
		t.Fatalf("edit shows %q +%d -%d, want a.go +2 -1", edit.Title, edit.Added, edit.Removed)
	}
	run := toolView(session.ToolCall{Title: "git status", Kind: session.ToolExecute})
	if run.Title != "git status" {
		t.Fatalf("command shows %q", run.Title)
	}
}
