package session

import (
	"context"
	"time"

	"github.com/google/uuid"
)

const prDraftTimeout = 25 * time.Second

// PRDraftInput summarizes a session's Git state for auto-generating PR fields.
type PRDraftInput struct {
	SessionTitle string
	Branch       string
	Base         string
	CommitLog    string
	DiffSummary  string
}

// GitCommit is one commit shown in the session's Git history timeline.
type GitCommit struct {
	Hash         string
	Subject      string
	RelativeTime string
	// Base marks the upstream merge-base commit where the session branched.
	Base bool
}

// PRDraft holds the pre-filled fields for the Create / Update PR dialog.
type PRDraft struct {
	Title          string
	Body           string
	CommitMessage  string
	Base           string
	Branch         string
	Files          int
	Additions      int
	Deletions      int
	HasUncommitted bool
	Generated      bool
	Commits        []GitCommit
}

// PRDraftGenerator auto-generates a PR title, body, and commit message from a
// session's changes.
type PRDraftGenerator interface {
	GeneratePRDraft(ctx context.Context, owner uuid.UUID, input PRDraftInput) (PRDraft, error)
}

const MaxPRDraftInput = 12000
