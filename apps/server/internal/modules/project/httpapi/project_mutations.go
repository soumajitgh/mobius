package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

func (h projectHandlers) withActivity(ctx context.Context, p *project.Project) (*httpkit.Response[Project], error) {
	stats, err := h.activity(ctx, middleware.PrincipalFrom(ctx).User.ID, p.ID)
	if err != nil {
		return nil, h.fail("list sessions for project", err)
	}
	return httpkit.Respond(projectView(*p, stats[p.ID])), nil
}

func (h projectHandlers) get(ctx context.Context, in *ProjectPath) (*httpkit.Response[Project], error) {
	p, err := h.projects.Get(ctx, in.ProjectID)
	if err != nil {
		return nil, h.fail("get project", err)
	}
	return h.withActivity(ctx, p)
}

func (h projectHandlers) create(ctx context.Context, in *httpkit.BodyInput[CreateProjectInput]) (*httpkit.Created[Project], error) {
	input := in.Body
	req := project.CreateRequest{
		Name:              httpkit.Trimmed(input.Name),
		Description:       httpkit.Trimmed(input.Description),
		RepositoryURL:     httpkit.Trimmed(input.RepositoryUrl),
		DefaultBranch:     httpkit.Trimmed(input.DefaultBranch),
		SetupInstructions: httpkit.Trimmed(input.SetupInstructions),
		SandboxImage:      httpkit.Trimmed(input.SandboxImage),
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
		return nil, httpkit.Invalid(fields)
	}
	connection, err := h.resolveGit(ctx, req.RepositoryURL, input.GitConnectionID)
	if err != nil {
		return nil, err
	}
	req.GitConnectionID = connection
	p, err := h.projects.Create(ctx, req)
	if err != nil {
		return nil, h.fail("create project", err)
	}
	return &httpkit.Created[Project]{Location: projectsPath + "/" + p.ID, Body: httpkit.Envelope[Project]{Data: projectView(*p, sessionStats{})}}, nil
}

type updateProjectRequest struct {
	ProjectPath
	Body UpdateProjectInput
}

func (h projectHandlers) update(ctx context.Context, in *updateProjectRequest) (*httpkit.Response[Project], error) {
	id := in.ProjectID
	input := in.Body
	req := project.UpdateRequest{
		Starred:           input.Starred,
		Name:              httpkit.TrimmedPtr(input.Name),
		Description:       httpkit.TrimmedPtr(input.Description),
		RepositoryURL:     httpkit.TrimmedPtr(input.RepositoryUrl),
		DefaultBranch:     httpkit.TrimmedPtr(input.DefaultBranch),
		SetupInstructions: httpkit.TrimmedPtr(input.SetupInstructions),
		SandboxImage:      httpkit.TrimmedPtr(input.SandboxImage),
	}
	fields := checkProjectFields(req.Name, req.Description, req.RepositoryURL, req.DefaultBranch, req.SetupInstructions)
	h.checkSandboxImage(fields, req.SandboxImage)
	if req.Name != nil && *req.Name == "" && fields["name"] == "" {
		fields["name"] = "required"
	}
	if len(fields) > 0 {
		return nil, httpkit.Invalid(fields)
	}
	if req.RepositoryURL != nil || input.GitConnectionID.Set {
		old, err := h.projects.Get(ctx, id)
		if err != nil {
			return nil, h.fail("read project Git connection", err)
		}
		remote := old.RepositoryURL
		if req.RepositoryURL != nil {
			remote = *req.RepositoryURL
		}
		selection := input.GitConnectionID
		if !selection.Set && old.RepositoryURL != "" {
			selection.Set = true
			if remote != "" && old.GitConnectionID != "" {
				selection.ID = &old.GitConnectionID
			}
		}
		connection, err := h.resolveGit(ctx, remote, selection)
		if err != nil {
			return nil, err
		}
		req.ExpectedGit = old
		req.GitConnectionID = &connection
	}
	if err := h.projects.Update(ctx, id, req); err != nil {
		return nil, h.fail("update project", err)
	}
	p, err := h.projects.Get(ctx, id)
	if err != nil {
		return nil, h.fail("get updated project", err)
	}
	return h.withActivity(ctx, p)
}

func (h projectHandlers) delete(ctx context.Context, in *ProjectPath) (*httpkit.NoContent, error) {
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
	case errors.Is(err, project.ErrGitChanged):
		return httpkit.FailureProviderConnectionConflict.Problem()
	case errors.As(err, &field):
		return httpkit.Invalid(httpkit.FieldErrors{field.Field: "invalid"})
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return httpkit.FailureUnavailable.Problem()
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		return httpkit.FailureInternalError.Problem()
	}
}

func checkProjectFields(name, description, repositoryURL, branch, setup *string) httpkit.FieldErrors {
	fields := httpkit.FieldErrors{}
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

func (h projectHandlers) checkSandboxImage(fields httpkit.FieldErrors, name *string) {
	switch {
	case name == nil || *name == "":
	case utf8.RuneCountInString(*name) > maxSandboxImage:
		fields["sandbox_image"] = "max"
	case h.images == nil || !h.images.HasImage(*name):
		fields["sandbox_image"] = "invalid"
	}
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

func (h projectHandlers) resolveGit(ctx context.Context, remote string, selection OptionalGitConnection) (string, error) {
	if selection.Set && selection.ID == nil {
		return "", nil
	}
	if selection.ID != nil && (*selection.ID == "" || h.git == nil) {
		return "", httpkit.Invalid(httpkit.FieldErrors{"git_connection_id": "invalid"})
	}
	if h.git == nil {
		return "", nil
	}
	id, err := h.git.SelectConnection(ctx, middleware.PrincipalFrom(ctx).User.ID, remote, selection.ID)
	switch {
	case err == nil:
		return id, nil
	case errors.Is(err, gitprovider.ErrAmbiguous):
		return "", httpkit.FailureGitConnectionRequired.Problem()
	case errors.Is(err, gitprovider.ErrUnavailableConnection), errors.Is(err, gitprovider.ErrInvalidHost):
		return "", httpkit.Invalid(httpkit.FieldErrors{"git_connection_id": "invalid"})
	default:
		return "", h.fail("select Git connection", err)
	}
}
