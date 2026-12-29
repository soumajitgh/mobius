package clilogin

import "testing"

func TestValidLink(t *testing.T) {
	for link, want := range map[string]bool{
		"https://claude.ai/oauth/authorize?x=1": true,
		"https://platform.claude.com/oauth":     true,
		"http://claude.ai/oauth":                false,
		"https://claude.ai.example.com/oauth":   false,
		"https://notclaude.ai/oauth":            false,
		"https://user@claude.ai/oauth":          false,
		"https://claude.ai:8443/oauth":          false,
	} {
		if got := validLink(link, []string{"claude.ai", "claude.com"}); got != want {
			t.Errorf("validLink(%q) = %v", link, got)
		}
	}
}
