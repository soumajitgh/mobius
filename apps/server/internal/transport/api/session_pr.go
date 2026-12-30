package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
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
	prSubmitBodyLimit  = 32 << 10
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

func (h sessionHandlers) getPR(w http.ResponseWriter, r *http.Request) {
	if h.pr == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	base := h.projectDefaultBranch(r.Context(), s.ProjectID)
	if s.PR != nil && s.PR.Base != "" {
		base = s.PR.Base
	}
	view := SessionPullRequestView{
		Branch:       protocol.Branch(s.ID),
		Base:         base,
		Busy:         h.isBusy(s.ID),
		GitConnected: h.hasGitConnection(r.Context(), s.OwnerID, s.ProjectID),
		PullRequest:  pullRequestView(s.PR),
		Commits:      []SessionGitCommit{},
	}
	if s.Status == session.Ready && h.gitHistory != nil {
		if dirty, commits, err := h.gitHistory.GitHistory(r.Context(), s.ID); err == nil {
			view.HasUncommitted = dirty
			view.Commits = gitCommitsView(commits)
		}
	}
	writeJSON(w, view)
}

func (h sessionHandlers) draftPR(w http.ResponseWriter, r *http.Request) {
	if h.pr == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	draft, err := h.pr.DraftPR(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "draft session PR", err)
		return
	}
	writeJSON(w, SessionPRDraft{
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
	})
}

func (h sessionHandlers) submitPR(w http.ResponseWriter, r *http.Request) {
	if h.pr == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	input, ok := decodeJSONLimit[SubmitPullRequestInput](w, r, prSubmitBodyLimit)
	if !ok {
		return
	}
	fields := fieldErrors{}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		fields["title"] = "required"
	} else if utf8.RuneCountInString(title) > maxPRTitleLength {
		fields["title"] = "max"
	}
	body := trimmed(input.Body)
	if utf8.RuneCountInString(body) > maxPRBodyLength {
		fields["body"] = "max"
	}
	base := trimmed(input.Base)
	if utf8.RuneCountInString(base) > maxPRBaseLength {
		fields["base"] = "max"
	}
	commitMessage := trimmed(input.CommitMessage)
	if utf8.RuneCountInString(commitMessage) > maxCommitMsgLength {
		fields["commit_message"] = "max"
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	req := session.PRRequest{
		Title:         title,
		Body:          body,
		Base:          base,
		CommitMessage: commitMessage,
		Draft:         input.Draft != nil && *input.Draft,
	}
	if err := h.pr.CreateOrUpdatePR(r.Context(), s.ID, req); err != nil {
		h.fail(w, "submit session PR", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) syncPR(w http.ResponseWriter, r *http.Request) {
	if h.pr == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	pr, err := h.pr.SyncPR(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "sync session PR", err)
		return
	}
	writeJSON(w, SessionPullRequestSync{PullRequest: pullRequestView(pr)})
}

func (h sessionHandlers) pushBranch(w http.ResponseWriter, r *http.Request) {
	if h.pr == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	input, ok := decodeOptionalJSON[PushBranchInput](w, r, defaultBodyLimit)
	if !ok {
		return
	}
	commitMessage := trimmed(input.CommitMessage)
	if utf8.RuneCountInString(commitMessage) > maxCommitMsgLength {
		writeFieldErrors(w, fieldErrors{"commit_message": "max"})
		return
	}
	if err := h.pr.PushBranch(r.Context(), s.ID, commitMessage); err != nil {
		h.fail(w, "push session branch", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) metrics(w http.ResponseWriter, r *http.Request) {
	if h.Monitor == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "metrics_unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	var after int64
	if values.Has("after") {
		parsed, err := strconv.ParseInt(values.Get("after"), 10, 64)
		if err != nil || parsed < 0 || len(values["after"]) > 1 {
			writeFieldErrors(w, fieldErrors{"after": "invalid"})
			return
		}
		after = parsed
	}
	h.Monitor.Touch()
	live := metrics.Ranges[0]
	data := h.Monitor.Session(s.ID, sessionMetricsSpan, after)
	col := func(key string) MonitoringSeriesColumn {
		if vals, ok := data.Table.Avg[key]; ok {
			return toSeriesColumn(vals)
		}
		return make(MonitoringSeriesColumn, len(data.Table.Times))
	}
	timestamps := data.Table.Times
	if timestamps == nil {
		timestamps = []int64{}
	}
	writeJSON(w, SessionMetrics{
		NowMs:         data.Now.UnixMilli(),
		SpanMs:        sessionMetricsSpan.Milliseconds(),
		PollMs:        live.Poll.Milliseconds(),
		GapMs:         live.Gap().Milliseconds(),
		Timestamps:    timestamps,
		Cpu:           col(metrics.SandboxCPU(s.ID)),
		Mem:           col(metrics.SandboxMem(s.ID)),
		MemLimitBytes: int64(data.MemLimit),
		CpuLimit:      float32(data.CPULimit),
	})
}
