package restapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
)

func (h projectHandlers) withActivity(ctx context.Context, p *project.Project) (*response[Project], error) {
	stats, err := h.activity(ctx, middleware.PrincipalFrom(ctx).User.ID, p.ID)
	if err != nil {
		return nil, h.fail("list sessions for project", err)
	}
	return respond(projectView(*p, stats[p.ID])), nil
}

func (h projectHandlers) get(ctx context.Context, in *ProjectPath) (*response[Project], error) {
	p, err := h.projects.Get(ctx, in.ProjectID)
	if err != nil {
		return nil, h.fail("get project", err)
	}
	return h.withActivity(ctx, p)
}

func (h projectHandlers) create(ctx context.Context, in *bodyInput[CreateProjectInput]) (*created[Project], error) {
	input := in.Body
	req := project.CreateRequest{
		Name:              trimmed(input.Name),
		Description:       trimmed(input.Description),
		RepositoryURL:     trimmed(input.RepositoryUrl),
		DefaultBranch:     trimmed(input.DefaultBranch),
		SetupInstructions: trimmed(input.SetupInstructions),
		SandboxImage:      trimmed(input.SandboxImage),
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
		return nil, invalid(fields)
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
	return &created[Project]{Location: projectsPath + "/" + p.ID, Body: Envelope[Project]{Data: projectView(*p, sessionStats{})}}, nil
}

type updateProjectRequest struct {
	ProjectPath
	Body UpdateProjectInput
}

func (h projectHandlers) update(ctx context.Context, in *updateProjectRequest) (*response[Project], error) {
	id := in.ProjectID
	input := in.Body
	req := project.UpdateRequest{
		Name:              trimmedPtr(input.Name),
		Description:       trimmedPtr(input.Description),
		RepositoryURL:     trimmedPtr(input.RepositoryUrl),
		DefaultBranch:     trimmedPtr(input.DefaultBranch),
		SetupInstructions: trimmedPtr(input.SetupInstructions),
		SandboxImage:      trimmedPtr(input.SandboxImage),
	}
	fields := checkProjectFields(req.Name, req.Description, req.RepositoryURL, req.DefaultBranch, req.SetupInstructions)
	h.checkSandboxImage(fields, req.SandboxImage)
	if req.Name != nil && *req.Name == "" && fields["name"] == "" {
		fields["name"] = "required"
	}
	if len(fields) > 0 {
		return nil, invalid(fields)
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

func (h projectHandlers) delete(ctx context.Context, in *ProjectPath) (*noContent, error) {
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
		return problem(http.StatusConflict, "provider_connection_conflict")
	case errors.As(err, &field):
		return invalid(fieldErrors{field.Field: "invalid"})
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return problem(http.StatusNotFound, "not_found")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return problem(http.StatusServiceUnavailable, "unavailable")
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		return problem(http.StatusInternalServerError, "internal_error")
	}
}

func checkProjectFields(name, description, repositoryURL, branch, setup *string) fieldErrors {
	fields := fieldErrors{}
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

func (h projectHandlers) checkSandboxImage(fields fieldErrors, name *string) {
	switch {
	case name == nil || *name == "":
	case utf8.RuneCountInString(*name) > maxSandboxImage:
		fields["sandbox_image"] = "max"
	case h.images == nil || !h.images.HasImage(*name):
		fields["sandbox_image"] = "invalid"
	}
}

func (h projectHandlers) sandboxImages(ctx context.Context, _ *noInput) (*response[SandboxImageList], error) {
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
	return respond(out), nil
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
		return "", invalid(fieldErrors{"git_connection_id": "invalid"})
	}
	if h.git == nil {
		return "", nil
	}
	id, err := h.git.SelectConnection(ctx, middleware.PrincipalFrom(ctx).User.ID, remote, selection.ID)
	switch {
	case err == nil:
		return id, nil
	case errors.Is(err, gitprovider.ErrAmbiguous):
		return "", problem(http.StatusConflict, "git_connection_required")
	case errors.Is(err, gitprovider.ErrUnavailableConnection), errors.Is(err, gitprovider.ErrInvalidHost):
		return "", invalid(fieldErrors{"git_connection_id": "invalid"})
	default:
		return "", h.fail("select Git connection", err)
	}
}
