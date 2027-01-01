package projectapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

func (h projectHandlers) withActivity(ctx context.Context, p *project.Project) (*rest.Response[Project], error) {
	stats, err := h.activity(ctx, middleware.PrincipalFrom(ctx).User.ID, p.ID)
	if err != nil {
		return nil, h.fail("list sessions for project", err)
	}
	return rest.Respond(projectView(*p, stats[p.ID])), nil
}

func (h projectHandlers) get(ctx context.Context, in *ProjectPath) (*rest.Response[Project], error) {
	p, err := h.projects.Get(ctx, in.ProjectID)
	if err != nil {
		return nil, h.fail("get project", err)
	}
	return h.withActivity(ctx, p)
}

func (h projectHandlers) create(ctx context.Context, in *rest.BodyInput[CreateProjectInput]) (*rest.Created[Project], error) {
	input := in.Body
	req := project.CreateRequest{
		Name:              rest.Trimmed(input.Name),
		Description:       rest.Trimmed(input.Description),
		RepositoryURL:     rest.Trimmed(input.RepositoryUrl),
		DefaultBranch:     rest.Trimmed(input.DefaultBranch),
		SetupInstructions: rest.Trimmed(input.SetupInstructions),
		SandboxImage:      rest.Trimmed(input.SandboxImage),
	}
	fields := checkProjectFields(&req.Name, &req.Description, &req.RepositoryURL, &req.DefaultBranch, &req.SetupInstructions)
	h.checkSandboxImage(fields, &req.SandboxImage)
	if req.Name == "" && fields["name"] == "" {
		if req.RepositoryURL != "" && fields["repository_url"] == "" {
			req.Name = repositoryName(req.RepositoryURL)
		}
		if req.Name == "" {
			fields["name"] = "required"
		}
	}
	if len(fields) > 0 {
		return nil, rest.Invalid(fields)
	}
	p, err := h.projects.Create(ctx, req)
	if err != nil {
		return nil, h.fail("create project", err)
	}
	return &rest.Created[Project]{Location: projectsPath + "/" + p.ID, Body: projectView(*p, sessionStats{})}, nil
}

type updateProjectRequest struct {
	ProjectPath
	Body UpdateProjectInput
}

func (h projectHandlers) update(ctx context.Context, in *updateProjectRequest) (*rest.Response[Project], error) {
	id := in.ProjectID
	input := in.Body
	req := project.UpdateRequest{
		Name:              rest.TrimmedPtr(input.Name),
		Description:       rest.TrimmedPtr(input.Description),
		RepositoryURL:     rest.TrimmedPtr(input.RepositoryUrl),
		DefaultBranch:     rest.TrimmedPtr(input.DefaultBranch),
		SetupInstructions: rest.TrimmedPtr(input.SetupInstructions),
		SandboxImage:      rest.TrimmedPtr(input.SandboxImage),
	}
	fields := checkProjectFields(req.Name, req.Description, req.RepositoryURL, req.DefaultBranch, req.SetupInstructions)
	h.checkSandboxImage(fields, req.SandboxImage)
	if req.Name != nil && *req.Name == "" && fields["name"] == "" {
		fields["name"] = "required"
	}
	if len(fields) > 0 {
		return nil, rest.Invalid(fields)
	}
	if err := h.projects.Update(ctx, id, req); err != nil {
		return nil, h.fail("update project", err)
	}
	if input.Starred != nil {
		if err := h.projects.SetStarred(ctx, id, *input.Starred); err != nil {
			return nil, h.fail("star project", err)
		}
	}
	p, err := h.projects.Get(ctx, id)
	if err != nil {
		return nil, h.fail("get updated project", err)
	}
	return h.withActivity(ctx, p)
}

func (h projectHandlers) delete(ctx context.Context, in *ProjectPath) (*rest.NoContent, error) {
	p, err := h.projects.Get(ctx, in.ProjectID)
	if err != nil {
		return nil, h.fail("get project to delete", err)
	}
	if h.sessions != nil {
		if bulk, ok := h.sessions.(projectSessionBulkDeleter); ok {
			if err := bulk.DeleteByProject(ctx, p.ID); err != nil {
				return nil, h.fail("delete sessions of deleted project", err)
			}
		} else {
			list, err := h.sessions.List(ctx, p.ID)
			if err != nil {
				return nil, h.fail("list sessions of deleted project", err)
			}
			for _, s := range list {
				if err := h.sessions.Delete(ctx, s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
					return nil, h.fail("delete session of deleted project", err)
				}
			}
		}
	}
	if err := h.projects.Delete(ctx, p.ID); err != nil && !errors.Is(err, project.ErrNotFound) {
		return nil, h.fail("delete project", err)
	}
	return nil, nil
}

func (h projectHandlers) fail(action string, err error) error {
	var field *project.FieldError
	switch {
	case errors.As(err, &field):
		return rest.Invalid(rest.FieldErrors{field.Field: "invalid"})
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return rest.NewProblem(http.StatusNotFound, "not_found")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		return rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
}

func checkProjectFields(name, description, repositoryURL, branch, setup *string) rest.FieldErrors {
	fields := rest.FieldErrors{}
	for _, f := range [...]struct {
		key   string
		value *string
		max   int
	}{
		{"name", name, maxProjectName},
		{"description", description, maxProjectDescription},
		{"repository_url", repositoryURL, maxRepositoryURL},
		{"default_branch", branch, maxBranch},
		{"setup_instructions", setup, maxSetupInstructions},
	} {
		if f.value != nil && utf8.RuneCountInString(*f.value) > f.max {
			fields[f.key] = "max"
		}
	}
	if repositoryURL != nil && *repositoryURL != "" && fields["repository_url"] == "" && !cloneableRemote(*repositoryURL) {
		fields["repository_url"] = "invalid"
	}
	return fields
}

func (h projectHandlers) checkSandboxImage(fields rest.FieldErrors, name *string) {
	switch {
	case name == nil || *name == "":
	case utf8.RuneCountInString(*name) > maxSandboxImage:
		fields["sandbox_image"] = "max"
	case h.images == nil || !h.images.HasImage(*name):
		fields["sandbox_image"] = "invalid"
	}
}

func (h projectHandlers) sandboxImages(ctx context.Context, _ *rest.NoInput) (*rest.Response[SandboxImageList], error) {
	out := SandboxImageList{Images: []SandboxImage{}}
	if h.images != nil {
		statuses, err := h.images.ImageStatuses(ctx)
		if err != nil {
			return nil, h.fail("list sandbox images", err)
		}
		for _, s := range statuses {
			out.Images = append(out.Images, SandboxImage{Name: s.Name, Reference: s.Reference, Available: s.Available})
		}
	}
	return rest.Respond(out), nil
}

func cloneableRemote(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && strings.Trim(u.Path, "/") != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}

func repositoryName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	return strings.TrimSuffix(parts[len(parts)-1], ".git")
}
