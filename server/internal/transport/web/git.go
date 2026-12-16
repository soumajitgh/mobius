package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

const (
	gitProvidersPath = settingsPath + "/git"
	gitConnectPath   = gitProvidersPath + "/connect"
)

// gitProviderCatalog lists the providers shown in the add dialog. Entries the
// server registry does not implement appear as coming soon.
var gitProviderCatalog = []settingsview.GitProviderOption{
	{
		ID: string(gitprovider.GitHub), Name: "GitHub", DefaultHost: "github.com", TokenLabel: "Classic personal access token", TokenPlaceholder: "ghp_…",
		// Opens GitHub's classic token form with the required scope selected.
		TokenURL:  "https://github.com/settings/tokens/new?description=Mobius&scopes=" + strings.Join(gitprovider.GitHubRequiredScopes, ","),
		TokenHelp: "Use a classic token with the repo scope, which lets Mobius clone now and push branches and open pull requests later. Add the workflow scope only if agents should edit GitHub Actions workflows. Fine-grained tokens are not supported.",
	},
	{
		ID: string(gitprovider.GitLab), Name: "GitLab", DefaultHost: "gitlab.com",
		HostPlaceholder:  "gitlab.com",
		HostHelp:         "Leave blank for gitlab.com, or enter your self-hosted GitLab hostname (for example, gitlab.example.com).",
		TokenLabel:       "Personal access token",
		TokenPlaceholder: "glpat-…",
		TokenURL:         "https://gitlab.com/-/user_settings/personal_access_tokens?name=Mobius&scopes=" + strings.Join(gitprovider.GitLabRequiredScopes, ","),
		TokenHelp:        "Use a personal access token with the api scope so Mobius can browse repositories, clone, push branches, and sync merge requests.",
	},
	{
		ID: string(gitprovider.Gitea), Name: "Gitea", DefaultHost: "gitea.com",
		HostPlaceholder:  "gitea.com",
		HostHelp:         "Leave blank for gitea.com, or enter your self-hosted Gitea or Forgejo hostname (for example, git.example.com).",
		TokenLabel:       "Access token",
		TokenPlaceholder: "Personal access token",
		TokenURL:         "https://gitea.com/user/settings/applications",
		TokenHelp:        "Create an access token with repository read/write and user read permissions so Mobius can browse repositories, clone, push branches, and sync pull requests.",
	},
	{ID: "bitbucket", Name: "Bitbucket"},
	{ID: "azure_devops", Name: "Azure DevOps"},
}

func (a llmAdmin) gitRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/settings/git", func(w http.ResponseWriter, r *http.Request) {
		a.renderGit(w, r, http.StatusOK, settingsview.GitSettings{}, nil)
	})
	r.Get("/settings/git/new", a.newGitProvider)
	r.Get("/settings/git/{provider}/replace", a.replaceGitToken)
	r.With(limit).Post("/settings/git/connect", a.connectGit)
	r.Post("/settings/git/{provider}/default", a.setDefaultGitProvider)
	r.Post("/settings/git/{provider}/disconnect", a.disconnectGit)
}

var gitKind = regexp.MustCompile(`^[a-z_]{1,32}$`)

func gitQueryKind(r *http.Request, key string) string {
	if kind := r.URL.Query().Get(key); gitKind.MatchString(kind) {
		return kind
	}
	return ""
}

func gitSaved(r *http.Request) string { return gitQueryKind(r, "git") }

// gitOptions marks which catalog entries this server supports.
func (a llmAdmin) gitOptions() []settingsview.GitProviderOption {
	options := make([]settingsview.GitProviderOption, len(gitProviderCatalog))
	for i, option := range gitProviderCatalog {
		kind := gitprovider.Kind(option.ID)
		option.Available = a.supports(kind)
		option.SupportsCustomHost = a.git.SupportsCustomHost(kind)
		if option.TokenLabel == "" {
			option.TokenLabel = "Personal access token"
		}
		options[i] = option
	}
	return options
}

func (a llmAdmin) supports(kind gitprovider.Kind) bool {
	for _, p := range a.git.Providers() {
		if p.Kind() == kind {
			return true
		}
	}
	return false
}

func gitOption(options []settingsview.GitProviderOption, id string) (settingsview.GitProviderOption, bool) {
	for _, option := range options {
		if option.ID == id && option.Available {
			return option, true
		}
	}
	return settingsview.GitProviderOption{}, false
}

// renderGit renders the Git providers page, or only fragment for an HTMX
// request that has one.
func (a llmAdmin) renderGit(w http.ResponseWriter, r *http.Request, status int, view settingsview.GitSettings, fragment templ.Component) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) && fragment != nil {
		a.render(w, r, http.StatusOK, fragment)
		return
	}
	connections, err := a.git.Connections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	options := a.gitOptions()
	view.Saved = gitSaved(r)
	view.Defaulted = gitQueryKind(r, "default")
	view.Connections = gitRows(options, connections, time.Now())
	view.CanAdd = len(view.Connections) < len(a.git.Providers())
	if view.Form.Action == "" {
		view.Form = addForm(options, connections, "")
	}
	a.render(w, r, status, settingsview.GitSettingsPage(view))
}

// tokenProblem explains why a provider refused or could not check a token.
func tokenProblem(err error, provider string) string {
	var missing *gitprovider.MissingScopesError
	switch {
	case errors.Is(err, gitprovider.ErrInvalidToken):
		return "Enter a valid access token."
	case errors.Is(err, gitprovider.ErrInvalidHost):
		return "Enter a valid HTTPS hostname (for example, git.example.com), without a path or credentials."
	case errors.Is(err, gitprovider.ErrTokenType):
		return "Use a classic personal access token. Fine-grained and app tokens are not supported."
	case errors.As(err, &missing):
		return "This token is missing the " + strings.Join(missing.Scopes, ", ") + " scope. Edit the token on " + provider + ", select it, and save again."
	case errors.Is(err, gitprovider.ErrRejected):
		return provider + " rejected this token. Check that it has not expired or been revoked."
	case errors.Is(err, gitprovider.ErrUnavailable):
		return provider + " could not verify the token. Try again."
	}
	return ""
}

func gitRows(options []settingsview.GitProviderOption, connections []gitprovider.Connection, now time.Time) []settingsview.GitProviderRow {
	usableCount := 0
	for _, c := range connections {
		if c.Status != gitprovider.StatusInvalid {
			usableCount++
		}
	}
	rows := make([]settingsview.GitProviderRow, 0, len(connections))
	for _, c := range connections {
		row := settingsview.GitProviderRow{
			ID: string(c.Provider), Name: c.ProviderName, Login: c.Login, Host: c.Host, TokenHint: c.TokenHint, Scopes: c.Scopes,
			Updated: c.UpdatedAt.Format("Jan 2, 2006"), Status: "Connected", Default: c.Default,
			CanSetDefault: usableCount > 1 && !c.Default && c.Status != gitprovider.StatusInvalid,
		}
		if option, ok := gitOption(options, row.ID); ok {
			row.Name = option.Name
		}
		if c.ExpiresAt != nil {
			row.Expires = c.ExpiresAt.Format("Jan 2, 2006")
			switch {
			case !c.ExpiresAt.After(now):
				row.Status, row.Warning = "Token expired", true
			case c.ExpiresAt.Before(now.Add(14 * 24 * time.Hour)):
				row.Status, row.Warning = "Expires soon", true
			}
		}
		if c.Managed {
			row.Managed, row.Variable = true, gitprovider.EnvironmentVariable(c.Provider)
			if !row.Warning {
				row.Status = "Managed by environment"
			}
		}
		switch c.Status {
		case gitprovider.StatusInvalid:
			row.Status, row.Warning = "Token invalid", true
			row.Problem = tokenProblem(c.Problem, row.Name)
		case gitprovider.StatusUnverified:
			row.Status, row.Warning = "Not verified", true
			row.Problem = row.Name + " could not be reached at startup. Mobius still uses the token and checks it before each clone."
		}
		if row.Managed && row.Problem != "" {
			row.Problem += " Update " + row.Variable + " and restart the server."
		}
		rows = append(rows, row)
	}
	return rows
}

// addForm preselects requested if available, otherwise the first supported
// provider that is not connected yet.
func addForm(options []settingsview.GitProviderOption, connections []gitprovider.Connection, requested string) settingsview.GitProviderSetup {
	marked := make([]settingsview.GitProviderOption, len(options))
	for i, option := range options {
		option.Connected = slices.ContainsFunc(connections, func(c gitprovider.Connection) bool {
			return string(c.Provider) == option.ID
		})
		marked[i] = option
	}
	form := settingsview.GitProviderSetup{Options: marked, Action: gitConnectPath}
	if requested != "" {
		if opt, ok := gitOption(marked, requested); ok {
			form.Provider = opt
			return form
		}
	}
	for _, option := range marked {
		if !option.Available {
			continue
		}
		if form.Provider.ID == "" {
			form.Provider = option
		}
		if !option.Connected {
			form.Provider = option
			break
		}
	}
	return form
}

func (a llmAdmin) newGitProvider(w http.ResponseWriter, r *http.Request) {
	connections, err := a.git.Connections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	a.renderGitDialog(w, r, http.StatusOK, addForm(a.gitOptions(), connections, gitQueryKind(r, "provider")))
}

func (a llmAdmin) setDefaultGitProvider(w http.ResponseWriter, r *http.Request) {
	option, ok := gitOption(a.gitOptions(), chi.URLParam(r, "provider"))
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	err := a.git.SetDefaultProvider(r.Context(), middleware.Principal(r).User.ID, gitprovider.Kind(option.ID))
	switch {
	case err == nil:
		redirectAdmin(w, r, gitProvidersPath+"?default="+option.ID)
	case errors.Is(err, gitprovider.ErrNotConnected):
		Error(w, r, http.StatusNotFound)
	default:
		a.logger.Errorw("set default Git provider", "provider", option.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
	}
}

func (a llmAdmin) connection(ctx context.Context, owner uuid.UUID, kind string) (gitprovider.Connection, bool, error) {
	connections, err := a.git.Connections(ctx, owner)
	if err != nil {
		return gitprovider.Connection{}, false, err
	}
	for _, c := range connections {
		if string(c.Provider) == kind {
			return c, true, nil
		}
	}
	return gitprovider.Connection{}, false, nil
}

func replaceForm(option settingsview.GitProviderOption, c gitprovider.Connection) settingsview.GitProviderSetup {
	host := ""
	if option.SupportsCustomHost && c.Host != "" && !strings.EqualFold(c.Host, option.DefaultHost) {
		host = c.Host
	}
	return settingsview.GitProviderSetup{Provider: option, Action: gitConnectPath, Replace: true, Login: c.Login, Host: host}
}

func (a llmAdmin) replaceGitToken(w http.ResponseWriter, r *http.Request) {
	option, ok := gitOption(a.gitOptions(), chi.URLParam(r, "provider"))
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	c, connected, err := a.connection(r.Context(), middleware.Principal(r).User.ID, option.ID)
	switch {
	case err != nil:
		Error(w, r, http.StatusServiceUnavailable)
	case !connected || c.Managed:
		Error(w, r, http.StatusNotFound)
	default:
		a.renderGitDialog(w, r, http.StatusOK, replaceForm(option, c))
	}
}

func (a llmAdmin) connectGit(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	owner := middleware.Principal(r).User.ID
	options := a.gitOptions()
	option, ok := gitOption(options, r.PostForm.Get("provider"))
	if !ok {
		form := settingsview.GitProviderSetup{Options: options, Action: gitConnectPath, ProviderError: "Choose a supported provider."}
		a.renderGitDialog(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	form := settingsview.GitProviderSetup{Options: options, Provider: option, Action: gitConnectPath}
	if r.PostForm.Get("replace") == "true" {
		c, connected, err := a.connection(r.Context(), owner, option.ID)
		if err != nil {
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
		if connected {
			form = replaceForm(option, c)
		}
	}
	host := strings.TrimSpace(r.PostForm.Get("host"))
	if option.SupportsCustomHost {
		form.Host = host
	} else {
		host = ""
	}
	token := strings.TrimSpace(r.PostForm.Get("token"))
	_, err := a.git.ConnectWithHost(r.Context(), owner, gitprovider.Kind(option.ID), token, host)
	switch {
	case err == nil:
		redirectAdmin(w, r, gitProvidersPath+"?git="+option.ID)
		return
	case errors.Is(err, gitprovider.ErrManaged):
		form.Error = option.Name + " is managed by " + gitprovider.EnvironmentVariable(gitprovider.Kind(option.ID)) + ". Change it in the server environment and restart."
	case errors.Is(err, gitprovider.ErrInvalidHost):
		form.HostError = tokenProblem(err, option.Name)
	case errors.Is(err, gitprovider.ErrUnavailable):
		form.Error = tokenProblem(err, option.Name)
	case tokenProblem(err, option.Name) != "":
		form.TokenError = tokenProblem(err, option.Name)
	default:
		a.logger.Errorw("save Git provider token", "provider", option.ID, "error", err)
		form.Error = "The token could not be saved."
	}
	a.renderGitDialog(w, r, http.StatusUnprocessableEntity, form)
}

// renderGitDialog returns the dialog form to HTMX, or the full Git providers
// page with the dialog open for a request without JavaScript.
func (a llmAdmin) renderGitDialog(w http.ResponseWriter, r *http.Request, status int, form settingsview.GitProviderSetup) {
	a.renderGit(w, r, status, settingsview.GitSettings{Form: form, DialogOpen: true}, settingsview.GitProviderForm(form))
}

func (a llmAdmin) disconnectGit(w http.ResponseWriter, r *http.Request) {
	option, ok := gitOption(a.gitOptions(), chi.URLParam(r, "provider"))
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	err := a.git.Disconnect(r.Context(), middleware.Principal(r).User.ID, gitprovider.Kind(option.ID))
	switch {
	case err == nil, errors.Is(err, gitprovider.ErrNotConnected):
		redirectAdmin(w, r, gitProvidersPath)
	case errors.Is(err, gitprovider.ErrManaged):
		Error(w, r, http.StatusConflict)
	default:
		Error(w, r, http.StatusServiceUnavailable)
	}
}
