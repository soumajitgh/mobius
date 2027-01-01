package sessionapi

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/monitoring/monitoringapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

const (
	sessionMetricsSpan = 5 * time.Minute
	maxPRTitleLength   = 200
	maxPRBodyLength    = 16384
	maxPRBaseLength    = 255
	maxCommitMsgLength = 500
)

func (h sessionHandlers) hasGitConnection(ctx context.Context, owner uuid.UUID, projectID string) bool {
	if h.Git == nil {
		return false
	}
	var repoURL string
	if h.Projects != nil && projectID != "" {
		if p, err := h.Projects.Get(ctx, projectID); err == nil && p != nil {
			repoURL = p.RepositoryURL
		}
	}
	return h.Git.HasConnectionForRemote(ctx, owner, repoURL)
}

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

func (h sessionHandlers) getPR(ctx context.Context, in *SessionPath) (*rest.Response[SessionPullRequestView], error) {
	if h.pr == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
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
		GitConnected: h.hasGitConnection(ctx, s.OwnerID, s.ProjectID),
		PullRequest:  pullRequestView(s.PR),
		Commits:      []SessionGitCommit{},
	}
	if s.Status == session.Ready && h.gitHistory != nil {
		if dirty, commits, err := h.gitHistory.GitHistory(ctx, s.ID); err == nil {
			view.HasUncommitted = dirty
			view.Commits = gitCommitsView(commits)
		}
	}
	return rest.Respond(view), nil
}

func (h sessionHandlers) draftPR(ctx context.Context, in *SessionPath) (*rest.Response[SessionPRDraft], error) {
	if h.pr == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	draft, err := h.pr.DraftPR(ctx, s.ID)
	if err != nil {
		return nil, h.fail("draft session PR", err)
	}
	return rest.Respond(SessionPRDraft{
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
	SessionPath
	Body SubmitPullRequestInput
}

func (h sessionHandlers) submitPR(ctx context.Context, in *submitSessionPullRequestRequest) (*rest.NoContent, error) {
	if h.pr == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	input := in.Body
	fields := rest.FieldErrors{}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		fields["title"] = "required"
	} else if utf8.RuneCountInString(title) > maxPRTitleLength {
		fields["title"] = "max"
	}
	body := rest.Trimmed(input.Body)
	if utf8.RuneCountInString(body) > maxPRBodyLength {
		fields["body"] = "max"
	}
	base := rest.Trimmed(input.Base)
	if utf8.RuneCountInString(base) > maxPRBaseLength {
		fields["base"] = "max"
	}
	commitMessage := rest.Trimmed(input.CommitMessage)
	if utf8.RuneCountInString(commitMessage) > maxCommitMsgLength {
		fields["commit_message"] = "max"
	}
	if len(fields) > 0 {
		return nil, rest.Invalid(fields)
	}
	req := session.PRRequest{
		Title:         title,
		Body:          body,
		Base:          base,
		CommitMessage: commitMessage,
		Draft:         input.Draft != nil && *input.Draft,
	}
	if err := h.pr.CreateOrUpdatePR(ctx, s.ID, req); err != nil {
		return nil, h.fail("submit session PR", err)
	}
	return nil, nil
}

func (h sessionHandlers) syncPR(ctx context.Context, in *SessionPath) (*rest.Response[SessionPullRequestSync], error) {
	if h.pr == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	pr, err := h.pr.SyncPR(ctx, s.ID)
	if err != nil {
		return nil, h.fail("sync session PR", err)
	}
	return rest.Respond(SessionPullRequestSync{PullRequest: pullRequestView(pr)}), nil
}

type pushSessionBranchRequest struct {
	SessionPath
	Body *PushBranchInput
}

func (h sessionHandlers) pushBranch(ctx context.Context, in *pushSessionBranchRequest) (*rest.NoContent, error) {
	if h.pr == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	commitMessage := ""
	if in.Body != nil {
		commitMessage = rest.Trimmed(in.Body.CommitMessage)
	}
	if utf8.RuneCountInString(commitMessage) > maxCommitMsgLength {
		return nil, rest.Invalid(rest.FieldErrors{"commit_message": "max"})
	}
	if err := h.pr.PushBranch(ctx, s.ID, commitMessage); err != nil {
		return nil, h.fail("push session branch", err)
	}
	return nil, nil
}

type getSessionMetricsRequest struct {
	SessionPath
	After int64 `query:"after" minimum:"0" doc:"Inclusive lower timestamp bound in Unix milliseconds."`
}

func (h sessionHandlers) metrics(ctx context.Context, in *getSessionMetricsRequest) (*rest.Response[SessionMetrics], error) {
	if h.Monitor == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "metrics_unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	h.Monitor.Touch()
	live := metrics.Ranges[0]
	data := h.Monitor.Session(s.ID, sessionMetricsSpan, in.After)
	col := func(key string) monitoringapi.MonitoringSeriesColumn {
		if vals, ok := data.Table.Avg[key]; ok {
			return monitoringapi.ToSeriesColumn(vals)
		}
		return make(monitoringapi.MonitoringSeriesColumn, len(data.Table.Times))
	}
	timestamps := data.Table.Times
	if timestamps == nil {
		timestamps = []int64{}
	}
	return rest.Respond(SessionMetrics{
		NowMs:         data.Now.UnixMilli(),
		SpanMs:        sessionMetricsSpan.Milliseconds(),
		PollMs:        live.Poll.Milliseconds(),
		GapMs:         live.Gap().Milliseconds(),
		Timestamps:    timestamps,
		Cpu:           col(metrics.SandboxCPU(s.ID)),
		Mem:           col(metrics.SandboxMem(s.ID)),
		MemLimitBytes: int64(data.MemLimit),
		CpuLimit:      float32(data.CPULimit),
	}), nil
}
