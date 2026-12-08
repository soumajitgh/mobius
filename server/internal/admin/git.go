package admin

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/admin/templates/pages"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
)

const gitProvidersPath = settingsPath + "/git"

func (a llmAdmin) gitRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/settings/git/{provider}/connect", a.connectGit)
	r.With(limit).Post("/settings/git/{provider}/connect", a.connectGit)
	r.Post("/settings/git/{provider}/disconnect", a.disconnectGit)
}

var gitKind = regexp.MustCompile(`^[a-z_]{1,32}$`)

func gitSaved(r *http.Request) string {
	if kind := r.URL.Query().Get("git"); gitKind.MatchString(kind) {
		return kind
	}
	return ""
}

func gitProviderRows(providers []gitprovider.Provider, connections []gitprovider.Connection, now time.Time) []pages.GitProviderRow {
	rows := make([]pages.GitProviderRow, 0, len(providers))
	for _, p := range providers {
		row := pages.GitProviderRow{ID: string(p.Kind()), Name: p.Name(), Status: "Not connected"}
		for _, c := range connections {
			if c.Provider != p.Kind() {
				continue
			}
			row.Connected, row.Status = true, "Connected"
			row.Detail = "Signed in as @" + c.Login + " on " + c.Host
			if c.TokenHint != "" {
				row.Detail += " · token ending " + c.TokenHint
			}
			if c.ExpiresAt != nil {
				if c.ExpiresAt.Before(now) {
					row.Status = "Token expired"
				} else {
					row.Detail += " · expires " + c.ExpiresAt.Format("Jan 2, 2006")
				}
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (a llmAdmin) gitProvider(w http.ResponseWriter, r *http.Request) (gitprovider.Provider, bool) {
	kind := gitprovider.Kind(chi.URLParam(r, "provider"))
	for _, p := range a.git.Providers() {
		if p.Kind() == kind {
			return p, true
		}
	}
	Error(w, r, http.StatusNotFound)
	return nil, false
}

func (a llmAdmin) connectGit(w http.ResponseWriter, r *http.Request) {
	provider, ok := a.gitProvider(w, r)
	if !ok {
		return
	}
	owner := middleware.Principal(r).User.ID
	form := pages.GitProviderSetup{
		ID: string(provider.Kind()), Name: provider.Name(), DefaultHost: provider.DefaultHost(),
		Action: gitProvidersPath + "/" + string(provider.Kind()) + "/connect",
	}
	connections, err := a.git.Connections(r.Context(), owner)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	for _, c := range connections {
		if c.Provider == provider.Kind() {
			form.Replace = true
			if c.Host != provider.DefaultHost() {
				form.Host = c.Host
			}
		}
	}
	if r.Method == http.MethodGet {
		a.renderGitSetup(w, r, http.StatusOK, form)
		return
	}
	if !parseForm(w, r) {
		return
	}
	form.Host = strings.TrimSpace(r.PostForm.Get("host"))
	token := strings.TrimSpace(r.PostForm.Get("token"))
	_, err = a.git.Connect(r.Context(), owner, provider.Kind(), form.Host, token)
	switch {
	case err == nil:
		redirectAdmin(w, r, settingsPath+"?git="+string(provider.Kind())+"#git-providers")
		return
	case errors.Is(err, gitprovider.ErrInvalidHost):
		form.HostError = "Enter a host name such as github.example.com."
	case errors.Is(err, gitprovider.ErrInvalidToken):
		form.TokenError = "Enter a valid access token."
	case errors.Is(err, gitprovider.ErrRejected):
		form.TokenError = provider.Name() + " rejected this token."
	case errors.Is(err, gitprovider.ErrUnavailable):
		form.Error = provider.Name() + " could not verify the token. Check the host and try again."
	default:
		a.logger.Errorw("save Git provider token", "provider", provider.Kind(), "error", err)
		form.Error = "The token could not be saved."
	}
	a.renderGitSetup(w, r, http.StatusUnprocessableEntity, form)
}

func (a llmAdmin) renderGitSetup(w http.ResponseWriter, r *http.Request, status int, form pages.GitProviderSetup) {
	a.renderSettings(w, r, status, pages.SettingsView{GitEditor: pages.GitProviderEditor(form)}, pages.GitProviderForm(form))
}

func (a llmAdmin) disconnectGit(w http.ResponseWriter, r *http.Request) {
	provider, ok := a.gitProvider(w, r)
	if !ok {
		return
	}
	err := a.git.Disconnect(r.Context(), middleware.Principal(r).User.ID, provider.Kind())
	switch {
	case err == nil, errors.Is(err, gitprovider.ErrNotConnected):
		redirectAdmin(w, r, settingsSection("git-providers"))
	default:
		Error(w, r, http.StatusServiceUnavailable)
	}
}
