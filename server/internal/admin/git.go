package admin

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/admin/templates/pages"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
)

const (
	gitProvidersPath = settingsPath + "/git"
	gitConnectPath   = gitProvidersPath + "/connect"
	gitSection       = "git-providers"
)

// gitProviderCatalog lists the providers shown in the add dialog. Entries the
// server registry does not implement appear as coming soon.
var gitProviderCatalog = []pages.GitProviderOption{
	{
		ID: string(gitprovider.GitHub), Name: "GitHub", TokenLabel: "Classic personal access token", TokenPlaceholder: "ghp_…",
		// Opens GitHub's classic token form with the required scope selected.
		TokenURL:  "https://github.com/settings/tokens/new?description=Mobius&scopes=" + strings.Join(gitprovider.GitHubRequiredScopes, ","),
		TokenHelp: "Use a classic token with the repo scope, which lets Mobius clone now and push branches and open pull requests later. Add the workflow scope only if agents should edit GitHub Actions workflows. Fine-grained tokens are not supported.",
	},
	{ID: "gitlab", Name: "GitLab"},
	{ID: "bitbucket", Name: "Bitbucket"},
	{ID: "azure_devops", Name: "Azure DevOps"},
}

func (a llmAdmin) gitRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/settings/git/new", a.newGitProvider)
	r.Get("/settings/git/{provider}/replace", a.replaceGitToken)
	r.With(limit).Post("/settings/git/connect", a.connectGit)
	r.Post("/settings/git/{provider}/disconnect", a.disconnectGit)
}

var gitKind = regexp.MustCompile(`^[a-z_]{1,32}$`)

func gitSaved(r *http.Request) string {
	if kind := r.URL.Query().Get("git"); gitKind.MatchString(kind) {
		return kind
	}
	return ""
}

// gitOptions marks which catalog entries this server supports.
func (a llmAdmin) gitOptions() []pages.GitProviderOption {
	options := make([]pages.GitProviderOption, len(gitProviderCatalog))
	for i, option := range gitProviderCatalog {
		option.Available = a.supports(gitprovider.Kind(option.ID))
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

func gitOption(options []pages.GitProviderOption, id string) (pages.GitProviderOption, bool) {
	for _, option := range options {
		if option.ID == id && option.Available {
			return option, true
		}
	}
	return pages.GitProviderOption{}, false
}

// fillGit adds the Git providers section to a settings view.
func (a llmAdmin) fillGit(r *http.Request, view *pages.SettingsView) error {
	connections, err := a.git.Connections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		return err
	}
	options := a.gitOptions()
	view.GitAvailable = true
	view.Git.Saved = gitSaved(r)
	view.Git.Connections = gitRows(options, connections, time.Now())
	view.Git.CanAdd = len(view.Git.Connections) < len(a.git.Providers())
	if view.Git.Form.Action == "" {
		view.Git.Form = addForm(options, connections)
	}
	return nil
}

// tokenProblem explains why a provider refused or could not check a token.
func tokenProblem(err error, provider string) string {
	var missing *gitprovider.MissingScopesError
	switch {
	case errors.Is(err, gitprovider.ErrInvalidToken):
		return "Enter a valid access token."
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

func gitRows(options []pages.GitProviderOption, connections []gitprovider.Connection, now time.Time) []pages.GitProviderRow {
	rows := make([]pages.GitProviderRow, 0, len(connections))
	for _, c := range connections {
		row := pages.GitProviderRow{ID: string(c.Provider), Name: c.ProviderName, Login: c.Login, Host: c.Host, TokenHint: c.TokenHint, Status: "Connected"}
		if option, ok := gitOption(options, row.ID); ok {
			row.Name = option.Name
		}
		details := []string{"Token saved"}
		if c.TokenHint != "" {
			details[0] = "Token ending " + c.TokenHint
		}
		if len(c.Scopes) > 0 {
			details = append(details, "Scopes: "+strings.Join(c.Scopes, ", "))
		}
		if c.ExpiresAt == nil {
			details = append(details, "No expiry reported")
		} else {
			row.Expires = c.ExpiresAt.Format("Jan 2, 2006")
			details = append(details, "Expires "+row.Expires)
			switch {
			case !c.ExpiresAt.After(now):
				row.Status, row.Warning = "Token expired", true
			case c.ExpiresAt.Before(now.Add(14 * 24 * time.Hour)):
				row.Status, row.Warning = "Expires soon", true
			}
		}
		row.Details = strings.Join(details, " · ")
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

// addForm preselects the first supported provider that is not connected yet.
func addForm(options []pages.GitProviderOption, connections []gitprovider.Connection) pages.GitProviderSetup {
	form := pages.GitProviderSetup{Options: options, Action: gitConnectPath}
	for _, option := range options {
		if !option.Available {
			continue
		}
		if form.Provider.ID == "" {
			form.Provider = option
		}
		if !slices.ContainsFunc(connections, func(c gitprovider.Connection) bool { return string(c.Provider) == option.ID }) {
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
	a.renderGitDialog(w, r, http.StatusOK, addForm(a.gitOptions(), connections))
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

func replaceForm(option pages.GitProviderOption, c gitprovider.Connection) pages.GitProviderSetup {
	return pages.GitProviderSetup{Provider: option, Action: gitConnectPath, Replace: true, Login: c.Login}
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
		form := pages.GitProviderSetup{Options: options, Action: gitConnectPath, ProviderError: "Choose a supported provider."}
		a.renderGitDialog(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	form := pages.GitProviderSetup{Options: options, Provider: option, Action: gitConnectPath}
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
	token := strings.TrimSpace(r.PostForm.Get("token"))
	_, err := a.git.Connect(r.Context(), owner, gitprovider.Kind(option.ID), token)
	switch {
	case err == nil:
		redirectAdmin(w, r, settingsPath+"?git="+option.ID+"#"+gitSection)
		return
	case errors.Is(err, gitprovider.ErrManaged):
		form.Error = option.Name + " is managed by " + gitprovider.EnvironmentVariable(gitprovider.Kind(option.ID)) + ". Change it in the server environment and restart."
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

// renderGitDialog returns the dialog form to HTMX, or the full settings page
// with the dialog open for a request without JavaScript.
func (a llmAdmin) renderGitDialog(w http.ResponseWriter, r *http.Request, status int, form pages.GitProviderSetup) {
	view := pages.SettingsView{Git: pages.GitSettings{Form: form, DialogOpen: true}}
	a.renderSettings(w, r, status, view, pages.GitProviderForm(form))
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
		redirectAdmin(w, r, settingsSection(gitSection))
	case errors.Is(err, gitprovider.ErrManaged):
		Error(w, r, http.StatusConflict)
	default:
		Error(w, r, http.StatusServiceUnavailable)
	}
}
