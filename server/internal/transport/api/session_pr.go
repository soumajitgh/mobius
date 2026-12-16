package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
)

const sessionMetricsSpan = 5 * time.Minute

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
	if _, ok := h.Sessions.(sessionPRService); !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	base := "main"
	if s.PR != nil && s.PR.Base != "" {
		base = s.PR.Base
	}
	var busy bool
	if turns, ok := h.Sessions.(turnTracker); ok && turns != nil {
		busy = turns.Running(s.ID)
	}
	view := SessionPullRequestView{
		Branch:       protocol.Branch(s.ID),
		Base:         base,
		Busy:         busy,
		GitConnected: h.hasGitConnection(r.Context(), s.OwnerID, s.ProjectID),
		PullRequest:  pullRequestView(s.PR),
		Commits:      []SessionGitCommit{},
	}
	if s.Status == session.Ready {
		if hist, ok := h.Sessions.(sessionGitHistoryReader); ok {
			if dirty, commits, err := hist.GitHistory(r.Context(), s.ID); err == nil {
				view.HasUncommitted = dirty
				view.Commits = gitCommitsView(commits)
			}
		}
	}
	writeJSON(w, view)
}

func (h sessionHandlers) draftPR(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.Sessions.(sessionPRService)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	draft, err := svc.DraftPR(r.Context(), s.ID)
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
	svc, ok := h.Sessions.(sessionPRService)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	input, err := decode[SubmitPullRequestInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		failure(w, identity.Fields{"title": "required"})
		return
	}
	req := session.PRRequest{
		Title:         title,
		Body:          trimmed(input.Body),
		Base:          trimmed(input.Base),
		CommitMessage: trimmed(input.CommitMessage),
		Draft:         input.Draft != nil && *input.Draft,
	}
	if err := svc.CreateOrUpdatePR(r.Context(), s.ID, req); err != nil {
		h.fail(w, "submit session PR", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) syncPR(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.Sessions.(sessionPRService)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	pr, err := svc.SyncPR(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "sync session PR", err)
		return
	}
	writeJSON(w, SessionPullRequestSync{PullRequest: pullRequestView(pr)})
}

func (h sessionHandlers) pushBranch(w http.ResponseWriter, r *http.Request) {
	svc, ok := h.Sessions.(sessionPRService)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	var commitMessage string
	if r.Body != nil && r.ContentLength != 0 {
		input, err := decode[PushBranchInput](w, r)
		if err != nil && !errors.Is(err, io.EOF) {
			failure(w, err)
			return
		}
		commitMessage = trimmed(input.CommitMessage)
	}
	if err := svc.PushBranch(r.Context(), s.ID, commitMessage); err != nil {
		h.fail(w, "push session branch", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) metrics(w http.ResponseWriter, r *http.Request) {
	if h.Monitor == nil {
		WriteProblem(w, http.StatusNotFound, "not_found")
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
			failure(w, identity.Fields{"after": "invalid"})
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
