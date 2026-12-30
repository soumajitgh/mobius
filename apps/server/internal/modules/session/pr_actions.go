package session

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/gitdiff"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// PRRequest carries user-reviewed fields for creating or updating a pull
// request via the session's agent (OpenHands style).
type PRRequest struct {
	Title         string
	Body          string
	Base          string
	CommitMessage string
	Draft         bool
}

// prReader is optionally implemented by GitCredentials (gitprovider.Service)
// to look up pull requests for a session's branch.
type prReader interface {
	PullRequestByBranch(ctx context.Context, owner uuid.UUID, remote, branch string) (*gitprovider.PullRequest, error)
}

// prInstructionProvider is optionally implemented by GitCredentials
// (gitprovider.Service) to supply provider-specific PR/MR creation steps.
type prInstructionProvider interface {
	PRInstructions(ctx context.Context, owner uuid.UUID, remote string, existingNumber int, base, branch string, draft bool) (string, bool)
}

const gitMetaScript = `set -eu
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
cd /workspace
dirty=0
if [ -n "$(git status --porcelain)" ]; then dirty=1; fi
printf 'DIRTY=%s\n' "$dirty"
upstream=$(git for-each-ref --format='%(refname)' refs/remotes/origin | grep -v '/HEAD$' | head -n 1 || true)
if git rev-parse -q --verify 'HEAD^{commit}' >/dev/null 2>&1; then
  if [ -n "$upstream" ]; then
    git log -n 15 --format='BRANCH%x1f%h%x1f%s%x1f%cr' "$upstream..HEAD" 2>/dev/null || true
    base=$(git merge-base HEAD "$upstream" 2>/dev/null || git rev-parse "$upstream^{commit}" 2>/dev/null || true)
    if [ -n "$base" ]; then
      git log -n 1 --format='BASE%x1f%h%x1f%s%x1f%cr' "$base" 2>/dev/null || true
    fi
  else
    git log -n 15 --format='BRANCH%x1f%h%x1f%s%x1f%cr' HEAD 2>/dev/null || true
  fi
fi`

// DraftPR inspects the session's changes and commit log and auto-generates PR
// title, body, and commit message using PRDraftGenerator, falling back to a
// deterministic summary if the generator is unavailable or fails.
func (m *Manager) DraftPR(ctx context.Context, id string) (PRDraft, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return PRDraft{}, err
	}
	if s.Status != Ready {
		return PRDraft{}, ErrNotReady
	}
	changes, err := m.Changes(ctx, id)
	if err != nil {
		return PRDraft{}, err
	}
	dirty, commits, commitLog := m.gitSummary(ctx, s.ProjectID, s.ID)

	base := changes.Base
	if base == "" {
		base = "main"
	}
	branch := protocol.Branch(s.ID)
	var additions, deletions int
	for _, f := range changes.Files {
		additions += f.Additions
		deletions += f.Deletions
	}

	draft := fallbackPRDraft(s.Title, branch, base, changes, additions, deletions, dirty)
	draft.Commits = commits
	if m.prDrafter == nil || len(changes.Files) == 0 {
		return draft, nil
	}

	genCtx, cancel := context.WithTimeout(ctx, prDraftTimeout)
	defer cancel()
	generated, err := m.prDrafter.GeneratePRDraft(genCtx, s.OwnerID, PRDraftInput{
		SessionTitle: s.Title,
		Branch:       branch,
		Base:         base,
		CommitLog:    commitLog,
		DiffSummary:  summarizeChangesForDraft(changes),
	})
	if err != nil {
		m.logger.Warnw("auto-generate PR draft; using fallback", "session", s.ID, "error", err)
		return draft, nil
	}
	draft.Title = generated.Title
	draft.Body = generated.Body
	draft.CommitMessage = generated.CommitMessage
	draft.Generated = true
	return draft, nil
}

// GitHistory returns whether the session workspace has uncommitted changes
// and the commit timeline on the session's branch plus its base commit.
func (m *Manager) GitHistory(ctx context.Context, id string) (dirty bool, commits []GitCommit, err error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return false, nil, err
	}
	if s.Status != Ready {
		return false, nil, ErrNotReady
	}
	dirty, commits, _ = m.gitSummary(ctx, s.ProjectID, s.ID)
	return dirty, commits, nil
}

func (m *Manager) gitSummary(ctx context.Context, projectID, sessionID string) (dirty bool, commits []GitCommit, commitLog string) {
	var out, stderr bytes.Buffer
	metaCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	code, err := m.runtime.ExecSession(metaCtx, projectID, sessionID, []string{"bash", "-c", gitMetaScript}, nil, &out, &stderr)
	if err != nil || code != 0 {
		return false, nil, ""
	}
	return parseGitMeta(out.String())
}

func parseGitMeta(raw string) (dirty bool, commits []GitCommit, commitLog string) {
	var logLines []string
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if line == "DIRTY=1" {
			dirty = true
			continue
		}
		if line == "DIRTY=0" {
			continue
		}
		parts := strings.Split(line, "\x1f")
		if len(parts) < 4 {
			continue
		}
		kind, hash, subject, rel := parts[0], parts[1], parts[2], parts[3]
		if hash == "" {
			continue
		}
		isBase := kind == "BASE"
		commits = append(commits, GitCommit{
			Hash:         hash,
			Subject:      subject,
			RelativeTime: rel,
			Base:         isBase,
		})
		if !isBase {
			logLines = append(logLines, hash+" "+subject)
		}
	}
	return dirty, commits, strings.Join(logLines, "\n")
}

func fallbackPRDraft(sessionTitle, branch, base string, changes Changes, additions, deletions int, dirty bool) PRDraft {
	title := strings.TrimSpace(sessionTitle)
	if title == "" || title == DefaultTitle {
		title = "Update " + branch
	}
	var body strings.Builder
	body.WriteString("## Summary\n")
	if len(changes.Files) == 0 {
		body.WriteString("- No file changes detected yet.\n")
	} else {
		fmt.Fprintf(&body, "- Updated %d file(s) (+%d / -%d)\n", len(changes.Files), additions, deletions)
		limit := min(len(changes.Files), 15)
		for _, f := range changes.Files[:limit] {
			fmt.Fprintf(&body, "- `%s` (%s)\n", f.Path(), f.Status)
		}
		if len(changes.Files) > limit {
			fmt.Fprintf(&body, "- ...and %d more file(s)\n", len(changes.Files)-limit)
		}
	}
	return PRDraft{
		Title:          title,
		Body:           strings.TrimSpace(body.String()),
		CommitMessage:  title,
		Base:           base,
		Branch:         branch,
		Files:          len(changes.Files),
		Additions:      additions,
		Deletions:      deletions,
		HasUncommitted: dirty,
	}
}

func summarizeChangesForDraft(changes Changes) string {
	var b strings.Builder
	for _, f := range changes.Files {
		fmt.Fprintf(&b, "file: %s (%s, +%d -%d)\n", f.Path(), f.Status, f.Additions, f.Deletions)
		for _, h := range f.Hunks {
			if b.Len() >= MaxPRDraftInput {
				return b.String()
			}
			fmt.Fprintf(&b, "  %s\n", h.Header())
			for _, l := range h.Lines {
				switch l.Op {
				case gitdiff.Add:
					fmt.Fprintf(&b, "  +%s\n", l.Text)
				case gitdiff.Remove:
					fmt.Fprintf(&b, "  -%s\n", l.Text)
				}
				if b.Len() >= MaxPRDraftInput {
					return b.String()
				}
			}
		}
	}
	return b.String()
}

// PushBranch instructs the session's agent (OpenHands style) to commit any
// uncommitted changes and push the session branch to origin without opening a
// pull request.
func (m *Manager) PushBranch(ctx context.Context, id, commitMessage string) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	branch := protocol.Branch(s.ID)
	commitMessage = strings.TrimSpace(commitMessage)
	var b strings.Builder
	fmt.Fprintf(&b, "Push the current session branch `%s` to `origin` (do NOT open or update a pull request).\n\n", branch)
	b.WriteString("Steps:\n")
	if commitMessage != "" {
		fmt.Fprintf(&b, "1. If there are uncommitted or untracked changes, stage them and commit with the message: %q\n", commitMessage)
	} else {
		b.WriteString("1. If there are uncommitted or untracked changes, stage them and commit with a clear, concise commit message.\n")
	}
	fmt.Fprintf(&b, "2. Run `git push -u origin %s`.\n", branch)
	b.WriteString("3. Report the pushed commit SHA and branch name concisely.")
	return m.Send(ctx, id, b.String())
}

// CreateOrUpdatePR instructs the session's agent (OpenHands style) to commit
// any uncommitted work, push the session branch, and create or update the pull
// or merge request using the connected Git provider's workflow.
func (m *Manager) CreateOrUpdatePR(ctx context.Context, id string, req PRRequest) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	prompt, err := m.buildPRPrompt(ctx, s, req)
	if err != nil {
		return err
	}
	return m.Send(ctx, id, prompt)
}

func (m *Manager) buildPRPrompt(ctx context.Context, s *Session, req PRRequest) (string, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return "", fmt.Errorf("%w: pull request title is required", ErrInvalid)
	}
	base := strings.TrimSpace(req.Base)
	if base == "" {
		base = "main"
	}
	branch := protocol.Branch(s.ID)
	commitMessage := strings.TrimSpace(req.CommitMessage)
	if commitMessage == "" {
		commitMessage = title
	}
	body := strings.TrimSpace(req.Body)

	existingNumber := 0
	if s.PR != nil && s.PR.Number > 0 {
		existingNumber = s.PR.Number
	}

	var step3 string
	if prompter, ok := m.git.(prInstructionProvider); ok && m.projects != nil {
		if p, err := m.projects.Get(ctx, s.ProjectID); err == nil && p != nil && p.RepositoryURL != "" {
			if custom, ok := prompter.PRInstructions(ctx, s.OwnerID, p.RepositoryURL, existingNumber, base, branch, req.Draft); ok {
				step3 = custom
			}
		}
	}
	if step3 == "" {
		if existingNumber > 0 {
			step3 = fmt.Sprintf("Update Pull Request #%d using `gh pr edit %d` with the title and body below.", existingNumber, existingNumber)
		} else {
			draftFlag := ""
			if req.Draft {
				draftFlag = " --draft"
			}
			step3 = fmt.Sprintf("Create the Pull Request using `gh pr create --base %s --head %s%s` with the title and body below (if a PR already exists for this branch, update it with `gh pr edit` instead).", base, branch, draftFlag)
		}
	}

	var b strings.Builder
	if existingNumber > 0 {
		fmt.Fprintf(&b, "Push latest changes on `%s` and update Pull Request #%d.\n\n", branch, existingNumber)
	} else if req.Draft {
		fmt.Fprintf(&b, "Push branch `%s` and open a Draft Pull Request targeting `%s`.\n\n", branch, base)
	} else {
		fmt.Fprintf(&b, "Push branch `%s` and open a Pull Request targeting `%s`.\n\n", branch, base)
	}
	b.WriteString("Steps:\n")
	fmt.Fprintf(&b, "1. If there are uncommitted or untracked changes, stage them and commit with message: %q\n", commitMessage)
	fmt.Fprintf(&b, "2. Push the branch with `git push -u origin %s`.\n", branch)
	fmt.Fprintf(&b, "3. %s\n", step3)
	b.WriteString("4. Reply with the Pull Request URL.\n\n")
	fmt.Fprintf(&b, "Title: %s\n", title)
	if body != "" {
		fmt.Fprintf(&b, "\nBody:\n%s\n", body)
	}
	return b.String(), nil
}

// SyncPR queries the connected Git provider for a pull request matching the
// session's branch and persists its latest state on the session.
func (m *Manager) SyncPR(ctx context.Context, id string) (*PullRequest, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	reader, ok := m.git.(prReader)
	if !ok || m.projects == nil {
		return s.PR, nil
	}
	p, err := m.projects.Get(ctx, s.ProjectID)
	if err != nil {
		return nil, err
	}
	found, err := reader.PullRequestByBranch(ctx, s.OwnerID, p.RepositoryURL, protocol.Branch(s.ID))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var pr *PullRequest
	if found != nil {
		pr = &PullRequest{
			Number:   found.Number,
			URL:      found.URL,
			State:    found.State,
			Title:    found.Title,
			Base:     found.Base,
			SyncedAt: now,
		}
	}
	if err := updateSessionPR(ctx, m.db, s.ID, pr, now); err != nil {
		return nil, err
	}
	return pr, nil
}

// launchPRSync refreshes the session's tracked PR in the background after a
// turn finishes cleanly.
func (m *Manager) launchPRSync(s Session) {
	if _, ok := m.git.(prReader); !ok || m.projects == nil {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		if _, err := m.SyncPR(ctx, s.ID); err != nil && m.ctx.Err() == nil {
			m.logger.Debugw("sync session pull request", "session", s.ID, "error", err)
		}
	}()
}
