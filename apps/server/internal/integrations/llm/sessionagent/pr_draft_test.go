package sessionagent

import (
	"strings"
	"testing"
)

func TestParsePRDraft(t *testing.T) {
	fenced := "```json\n{\"title\":\"feat: add PR management\",\"body\":\"## Summary\\n- Add PR support\",\"commit_message\":\"feat(pr): add PR management\"}\n```"
	draft, err := parsePRDraft(fenced)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Title != "feat: add PR management" || draft.CommitMessage != "feat(pr): add PR management" || !strings.Contains(draft.Body, "## Summary") {
		t.Fatalf("unexpected parsed draft: %+v", draft)
	}

	noCommit, err := parsePRDraft(`{"title":"Fix login","body":"Fixes a nil pointer."}`)
	if err != nil {
		t.Fatal(err)
	}
	if noCommit.CommitMessage != "Fix login" {
		t.Fatalf("expected commit_message fallback to title, got %q", noCommit.CommitMessage)
	}

	if _, err := parsePRDraft(`{"title":"","body":"x"}`); err == nil {
		t.Fatal("expected error for empty title")
	}
}
