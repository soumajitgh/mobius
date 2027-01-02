package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

const (
	sessionMetricsSpan = 5 * time.Minute
	maxPRTitleLength   = 200
	maxPRBodyLength    = 16384
	maxPRBaseLength    = 255
	maxCommitMsgLength = 500
)

func (h sessionHandlers) projectDefaultBranch(ctx context.Context, projectID string) string {
	if h.Projects != nil && projectID != "" {
		if p, err := h.Projects.Get(ctx, projectID); err == nil && p != nil && p.DefaultBranch != "" {
			return p.DefaultBranch
		}
	}
	return "main"
}

func gitCommitsView(commits []session.GitCommit) []SessionGitCommit {
	out := make([]SessionGitCommit, 0, len(commits))
	for _, c := range commits {
		out = append(out, SessionGitCommit{
			Hash:         c.Hash,
			Subject:      c.Subject,
			RelativeTime: c.RelativeTime,
			Base:         c.Base,
		})
	}
	return out
}

func (h sessionHandlers) getPR(ctx context.Context, in *SessionPath) (*httpkit.Response[SessionPullRequestView], error) {
	if h.pr == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	base := h.projectDefaultBranch(ctx, s.ProjectID)
	if s.PR != nil && s.PR.Base != "" {
		base = s.PR.Base
	}
	view := SessionPullRequestView{
		Branch:       protocol.Branch(s.ID),
		Base:         base,
		Busy:         h.isBusy(s.ID),
		GitConnected: h.Git != nil && h.Git.HasConnectionForRemote(gitprovider.WithConnection(ctx, s.GitConnectionID), s.OwnerID, s.RepositoryURL),
		PullRequest:  pullRequestView(s.PR),
		Commits:      []SessionGitCommit{},
	}
	if s.Status == session.Ready && h.gitHistory != nil {
		if dirty, commits, err := h.gitHistory.GitHistory(ctx, s.ID); err == nil {
			view.HasUncommitted = dirty
			view.Commits = gitCommitsView(commits)
		}
	}
	return httpkit.Respond(view), nil
}

func (h sessionHandlers) draftPR(ctx context.Context, in *SessionPath) (*httpkit.Response[SessionPRDraft], error) {
	if h.pr == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	draft, err := h.pr.DraftPR(ctx, s.ID)
	if err != nil {
		return nil, h.fail("draft session PR", err)
	}
	return httpkit.Respond(SessionPRDraft{
		Title:          draft.Title,
		Body:           draft.Body,
		CommitMessage:  draft.CommitMessage,
		Base:           draft.Base,
		Branch:         draft.Branch,
		Files:          draft.Files,
		Additions:      draft.Additions,
		Deletions:      draft.Deletions,
		HasUncommitted: draft.HasUncommitted,
		Generated:      draft.Generated,
		Commits:        gitCommitsView(draft.Commits),
	}), nil
}

type submitSessionPullRequestRequest struct {
	httpkit.RetryHeader
	SessionPath
	Body SubmitPullRequestInput
}

func (h sessionHandlers) submitPR(ctx context.Context, in *submitSessionPullRequestRequest) (*httpkit.Created[SessionTurn], error) {
	if h.pr == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	input := in.Body
	fields := httpkit.FieldErrors{}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		fields["title"] = "required"
	} else if utf8.RuneCountInString(title) > maxPRTitleLength {
		fields["title"] = "max"
	}
	body := httpkit.Trimmed(input.Body)
	if utf8.RuneCountInString(body) > maxPRBodyLength {
		fields["body"] = "max"
	}
	base := httpkit.Trimmed(input.Base)
	if utf8.RuneCountInString(base) > maxPRBaseLength {
		fields["base"] = "max"
	}
	commitMessage := httpkit.Trimmed(input.CommitMessage)
	if utf8.RuneCountInString(commitMessage) > maxCommitMsgLength {
		fields["commit_message"] = "max"
	}
	if len(fields) > 0 {
		return nil, httpkit.Invalid(fields)
	}
	req := session.PRRequest{
		Title:         title,
		Body:          body,
		Base:          base,
		CommitMessage: commitMessage,
		Draft:         input.Draft != nil && *input.Draft,
	}
	ctx, turnID := session.NewTurnContext(ctx)
	if err := h.pr.CreateOrUpdatePR(ctx, s.ID, req); err != nil {
		return nil, h.fail("submit session PR", err)
	}
	return h.accepted(ctx, s.ID, turnID)
}

func (h sessionHandlers) syncPR(ctx context.Context, in *SessionPath) (*httpkit.Response[SessionPullRequestSync], error) {
	if h.pr == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	pr, err := h.pr.SyncPR(ctx, s.ID)
	if err != nil {
		return nil, h.fail("sync session PR", err)
	}
	return httpkit.Respond(SessionPullRequestSync{PullRequest: pullRequestView(pr)}), nil
}

type pushSessionBranchRequest struct {
	httpkit.RetryHeader
	SessionPath
	Body *PushBranchInput
}

func (h sessionHandlers) pushBranch(ctx context.Context, in *pushSessionBranchRequest) (*httpkit.Created[SessionTurn], error) {
	if h.pr == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	commitMessage := ""
	if in.Body != nil {
		commitMessage = httpkit.Trimmed(in.Body.CommitMessage)
	}
	if utf8.RuneCountInString(commitMessage) > maxCommitMsgLength {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"commit_message": "max"})
	}
	ctx, turnID := session.NewTurnContext(ctx)
	if err := h.pr.PushBranch(ctx, s.ID, commitMessage); err != nil {
		return nil, h.fail("push session branch", err)
	}
	return h.accepted(ctx, s.ID, turnID)
}

type getSessionMetricsRequest struct {
	SessionPath
	httpkit.MetricsWindow
}

func (h sessionHandlers) metrics(ctx context.Context, in *getSessionMetricsRequest) (*httpkit.Response[SessionMetrics], error) {
	if h.Monitor == nil {
		return nil, httpkit.FailureMetricsUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	h.Monitor.Touch()
	live := monitoring.Ranges[0]
	from, to, err := in.Bounds()
	if err != nil {
		return nil, err
	}
	data := h.Monitor.Session(s.ID, sessionMetricsSpan, from)
	data.Table = monitoring.TrimTable(data.Table, from, to)
	col := func(key string) httpkit.MonitoringSeriesColumn {
		if vals, ok := data.Table.Avg[key]; ok {
			return httpkit.ToSeriesColumn(vals)
		}
		return make(httpkit.MonitoringSeriesColumn, len(data.Table.Times))
	}
	timestamps := data.Table.Times
	if timestamps == nil {
		timestamps = []int64{}
	}
	return httpkit.Respond(SessionMetrics{
		NowMs:         data.Now.UnixMilli(),
		SpanMs:        sessionMetricsSpan.Milliseconds(),
		PollMs:        live.Poll.Milliseconds(),
		GapMs:         live.Gap().Milliseconds(),
		Timestamps:    timestamps,
		Cpu:           col(monitoring.SandboxCPU(s.ID)),
		Mem:           col(monitoring.SandboxMem(s.ID)),
		MemLimitBytes: int64(data.MemLimit),
		CpuLimit:      float32(data.CPULimit),
	}), nil
}
