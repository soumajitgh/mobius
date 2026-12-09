package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

type stepDefinition struct{ id, title, idle string }

// buildSteps mirror the stages Provision reports, in order.
var buildSteps = []stepDefinition{
	{sandbox.StepPrepare, "Prepare workspace", "Reserve the build slot and load the LLM profile"},
	{sandbox.StepClone, "Clone repository", "Fetch the code into the project workspace"},
	{sandbox.StepBuilder, "Start builder", "Snapshot the source and audit the base image"},
	{sandbox.StepAgent, "Install toolchain", "An OpenCode agent installs what the project needs"},
	{sandbox.StepValidate, "Validate image", "Run checks in a fresh container as the runtime user"},
	{sandbox.StepPublish, "Publish image", "Tag the validated image for this project"},
}

// provisionView describes a project's latest build. Log lines after the byte
// offset after are included; a smaller log means a new build started.
func (a projectAdmin) provisionView(r *http.Request, p *project.Project, after int64) (pages.ProvisionView, error) {
	v := pages.ProvisionView{ProjectID: p.ID, State: pages.ProvisionIdle}
	s, err := a.Sandboxes.Get(r.Context(), p.ID)
	if errors.Is(err, sandbox.ErrNotFound) {
		s, err = nil, nil
	}
	if err != nil {
		return v, err
	}
	job := a.Jobs.State(p.ID)
	events, err := a.Sandboxes.Progress(p.ID)
	if err != nil {
		return v, err
	}
	now := time.Now()
	v.State, v.Error = buildState(s, job)
	switch v.State {
	case pages.ProvisionQueued:
		v.StateLabel, v.Headline = "Queued", "Waiting for the build slot"
		v.Summary = "One sandbox builds at a time on this server."
		if job.Position > 1 {
			v.Summary = fmt.Sprintf("%d builds are ahead of this one. One sandbox builds at a time on this server.", job.Position-1)
		}
		// The log still describes the previous build.
		events = nil
	case pages.ProvisionBuilding:
		v.StateLabel, v.Headline = "Building", "Building your sandbox"
		v.Summary = "This usually takes a few minutes. You can leave this page; the build keeps running."
	case pages.ProvisionReady:
		v.StateLabel, v.Headline = "Ready", "Sandbox ready"
		v.Summary = "The validated image is published. Sessions will start from it."
		if s != nil && s.ImageTag != "" {
			v.Summary = "Sessions will start from " + s.ImageTag + "."
		}
	case pages.ProvisionFailed:
		v.StateLabel, v.Headline = "Failed", "The sandbox build failed"
		if s != nil && s.ImageID != "" {
			v.Summary = "The previously validated image is still available."
		}
	case pages.ProvisionCancelled:
		v.StateLabel, v.Headline = "Cancelled", "The build was cancelled"
		if s != nil && s.ImageID != "" {
			v.Summary = "The previously validated image is still available."
		}
	default:
		v.StateLabel, v.Headline = "Not built", "This project has no sandbox yet"
		v.Summary = "Build a sandbox image to run sessions in this project."
	}
	v.Steps = steps(events, v.State)
	v.Polling = v.State == pages.ProvisionQueued || v.State == pages.ProvisionBuilding
	v.CanCancel = job.Queued || job.Running
	v.CanRetry = !v.Polling
	if v.CanRetry {
		if v.Profiles, err = a.profiles(r.Context(), middleware.Principal(r).User.ID); err != nil {
			return v, err
		}
		if s != nil {
			v.ProfileID = s.ProfileID
		}
	}
	if v.Error != "" {
		v.ErrorDetail = v.Error
		v.Error = explainBuildError(v.Error)
	}
	if len(events) > 0 {
		v.Elapsed = elapsed(events, v.Polling, now)
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Check == nil {
				v.Activity = events[i].Message
				break
			}
		}
		if !v.Polling {
			v.Activity = ""
		}
		last := events[len(events)-1].Offset
		v.Offset = last
		if after > last {
			v.ResetLog, after = true, 0
		}
	} else if after > 0 {
		v.ResetLog = true
	}
	for _, e := range events {
		if e.Offset > after {
			v.Lines = append(v.Lines, logLine(e))
		}
	}
	v.Checks, v.ChecksPassed = checks(events)
	v.Facts = facts(p, s, a.profileLabel(r, s))
	return v, nil
}

// buildState combines the sandbox record with this process's queue. A build
// started by the CLI shows as building from the record alone.
func buildState(s *sandbox.Sandbox, job sandbox.JobState) (string, string) {
	switch {
	case job.Running || (s != nil && s.Building()):
		return pages.ProvisionBuilding, ""
	case job.Queued:
		return pages.ProvisionQueued, ""
	case s == nil:
		if job.Error != "" {
			return pages.ProvisionFailed, job.Error
		}
		return pages.ProvisionIdle, ""
	}
	message := s.LastError
	if message == "" {
		message = job.Error
	}
	switch s.Stage {
	case "ready":
		return pages.ProvisionReady, ""
	case "cancelled":
		return pages.ProvisionCancelled, message
	case "failed", "unhealthy":
		return pages.ProvisionFailed, message
	}
	if job.Error != "" {
		return pages.ProvisionFailed, job.Error
	}
	if s.ImageID != "" {
		return pages.ProvisionReady, ""
	}
	return pages.ProvisionIdle, ""
}

func steps(events []sandbox.ProgressEvent, state string) []pages.StepView {
	out := make([]pages.StepView, len(buildSteps))
	started := make([]time.Time, len(buildSteps))
	for i, d := range buildSteps {
		out[i] = pages.StepView{ID: d.id, Title: d.title, Detail: d.idle, State: "pending"}
	}
	index := func(id string) int {
		for i, d := range buildSteps {
			if d.id == id {
				return i
			}
		}
		return -1
	}
	for _, e := range events {
		i := index(e.Step)
		if i < 0 {
			continue
		}
		step := &out[i]
		switch e.State {
		case sandbox.StateStarted:
			step.State, step.Detail, step.Duration = "active", e.Message, ""
			started[i] = e.Time
			if e.Step == sandbox.StepAgent && e.Attempt > 0 {
				step.Title, step.Attempt = "Repair toolchain", fmt.Sprintf("repair %d of 3", e.Attempt)
				// A repair round validates again.
				v := &out[index(sandbox.StepValidate)]
				v.State, v.Duration, v.Detail = "pending", "", "Validate again after the repair"
			}
			if e.Step == sandbox.StepValidate && e.Attempt > 0 {
				step.Attempt = fmt.Sprintf("round %d", e.Attempt+1)
			}
		case sandbox.StateInfo:
			if e.Check == nil {
				step.Detail = e.Message
			}
		case sandbox.StateDone:
			step.State, step.Detail = "done", e.Message
			if !started[i].IsZero() {
				step.Duration = duration(e.Time.Sub(started[i]))
			}
		case sandbox.StateFailed, sandbox.StateCancelled:
			step.State = e.State
			if !started[i].IsZero() {
				step.Duration = duration(e.Time.Sub(started[i]))
			}
		}
	}
	switch state {
	case pages.ProvisionReady:
		// A build from before progress logging, or a log since removed.
		if len(events) == 0 {
			for i := range out {
				out[i].State = "done"
			}
		}
	case pages.ProvisionBuilding:
		if len(events) == 0 {
			out[0].State, out[0].Detail = "active", "Starting the build"
		}
	case pages.ProvisionFailed, pages.ProvisionCancelled:
		// The process may have stopped before it could record the failure.
		for i := range out {
			if out[i].State == "active" {
				out[i].State = map[bool]string{true: "cancelled", false: "failed"}[state == pages.ProvisionCancelled]
			}
		}
	}
	return out
}

func logLine(e sandbox.ProgressEvent) pages.LogLine {
	line := pages.LogLine{Time: e.Time.UTC().Format("15:04:05"), Stamp: e.Time.UTC().Format(time.RFC3339), Step: e.Step, Kind: e.State, Text: e.Message}
	if c := e.Check; c != nil {
		switch {
		case c.Exit == 0:
			line.Kind, line.Text = "pass", "✓ "+c.Name
		case c.Advisory:
			line.Kind, line.Text = "advisory", fmt.Sprintf("• %s (advisory, exit %d)", c.Name, c.Exit)
		default:
			line.Kind, line.Text = "fail", fmt.Sprintf("✗ %s (exit %d)", c.Name, c.Exit)
		}
	}
	if e.Attempt > 0 && e.State == sandbox.StateStarted {
		line.Text += fmt.Sprintf(" [attempt %d]", e.Attempt+1)
	}
	return line
}

// checks returns the results of the latest validation round.
func checks(events []sandbox.ProgressEvent) ([]pages.CheckView, int) {
	round := -1
	for _, e := range events {
		if e.Check != nil {
			round = e.Attempt
		}
	}
	var out []pages.CheckView
	passed := 0
	for _, e := range events {
		c := e.Check
		if c == nil || e.Attempt != round {
			continue
		}
		view := pages.CheckView{Name: c.Name, Dir: c.Dir, Expected: c.Expected, Output: c.Output, Exit: c.Exit, Passed: c.Exit == 0, Advisory: c.Advisory}
		if view.Passed {
			passed++
		}
		out = append(out, view)
	}
	return out, passed
}

func (a projectAdmin) profileLabel(r *http.Request, s *sandbox.Sandbox) string {
	if s == nil || s.ProfileID == "" || a.llm == nil {
		return ""
	}
	profiles, err := a.llm.ListProfiles(r.Context(), middleware.Principal(r).User.ID)
	if err == nil {
		for _, p := range profiles {
			if p.ID == s.ProfileID {
				return p.Name + " · " + p.Model
			}
		}
	}
	return s.ProfileID
}

func facts(p *project.Project, s *sandbox.Sandbox, profile string) []pages.Fact {
	branch := p.DefaultBranch
	if branch == "" {
		branch = "Repository default"
	}
	out := []pages.Fact{
		{Label: "Project ID", Value: p.ID, Mono: true},
		{Label: "Repository", Value: or(p.RepositoryURL, "Empty repository"), Mono: p.RepositoryURL != ""},
		{Label: "Branch", Value: branch, Mono: p.DefaultBranch != ""},
		{Label: "Created", Value: p.CreatedAt.UTC().Format("Jan 2, 2006 15:04 UTC")},
	}
	if s != nil {
		out = append(out,
			pages.Fact{Label: "Sandbox ID", Value: s.ID, Mono: true},
			pages.Fact{Label: "Stage", Value: or(s.Stage, "not started"), Mono: true},
			pages.Fact{Label: "Status", Value: string(s.Status) + " · " + string(s.Health), Mono: true},
		)
		for _, f := range []pages.Fact{
			{Label: "LLM profile", Value: profile},
			{Label: "Commit", Value: s.RepositoryCommit, Mono: true},
			{Label: "Base image", Value: s.BaseImageID, Mono: true},
			{Label: "Image tag", Value: s.ImageTag, Mono: true},
			{Label: "Image ID", Value: s.ImageID, Mono: true},
			{Label: "Container", Value: s.ContainerID, Mono: true},
			{Label: "Published", Value: s.ProvisionedAt, Mono: true},
		} {
			if f.Value != "" {
				out = append(out, f)
			}
		}
		if s.RepairAttempts > 0 {
			out = append(out, pages.Fact{Label: "Repair rounds", Value: fmt.Sprint(s.RepairAttempts), Mono: true})
		}
	}
	return append(out, pages.Fact{Label: "Progress log", Value: "projects/" + p.ID + "/logs/provisioning.jsonl", Mono: true})
}

func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func elapsed(events []sandbox.ProgressEvent, running bool, now time.Time) string {
	end := events[len(events)-1].Time
	if running {
		end = now
	}
	return duration(end.Sub(events[0].Time))
}

func duration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// explainBuildError turns common build failures into next steps. The raw
// message stays visible beside it.
func explainBuildError(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "another provisioner owns the build slot"):
		return "Another build, possibly from the CLI, is using the build slot. Retry when it finishes."
	case strings.Contains(lower, "exhausted its validation budget"):
		return "The environment kept failing the same checks. Review the failed checks in the build details, add setup instructions, and retry."
	case strings.Contains(lower, "oauth profiles are unsupported"):
		return "ChatGPT sign-in profiles cannot build sandboxes. Choose a profile that uses an API key."
	case strings.Contains(lower, "context canceled"), strings.Contains(lower, "interrupted"):
		return "The build stopped before it finished."
	case strings.Contains(lower, "deadline exceeded"):
		return "The build exceeded its 30-minute limit."
	case strings.Contains(lower, sandbox.BaseImageTag), strings.Contains(lower, "no such image"):
		return "The Mobius base image is missing. Run make sandbox-base-pull (or make sandbox-base) on the server host, then retry."
	case strings.Contains(lower, "repository git operation"):
		return "Git could not clone the repository. Check the URL and branch, and connect a Git provider for private repositories."
	case strings.Contains(lower, "opencode builder turn failed"):
		return "The setup agent stopped with an error. Check the LLM profile's key and model, then retry."
	}
	return message
}
