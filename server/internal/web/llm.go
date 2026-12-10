package web

import (
	"bytes"
	"context"
	"net/http"
	"strconv"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
	"go.uber.org/zap"
)

const (
	settingsPath  = "/web/settings"
	providersPath = settingsPath + "/providers"
	connectPath   = providersPath + "/connect"
	profilesPath  = settingsPath + "/llm-profiles"
)

type llmAdmin struct {
	llm      *llm.Service
	git      *gitprovider.Service
	identity *identity.Service
	oauth    *oauthAttempts
	logger   *zap.SugaredLogger
}

func (a llmAdmin) routes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/settings/providers/connect", a.connect)
	r.With(limit).Post("/settings/providers/connect", a.connect)
	r.Get("/settings/providers/{id}/replace", a.replace)
	r.With(limit).Post("/settings/providers/{id}/replace", a.replace)
	r.Post("/settings/providers/{id}/remove", a.removeProvider)
	r.With(limit).Post("/settings/providers/{id}/reconnect", a.reconnect)
	r.With(limit).Post("/settings/providers/{id}/signout", a.signOutChatGPT)
	r.Get("/settings/providers/oauth/{attempt}", a.oauthStatus)
	r.Post("/settings/providers/oauth/{attempt}/cancel", a.cancelOAuth)

	r.With(limit).Get("/settings/providers/{id}/models", a.profileModels)
	r.Get("/settings/llm-profiles/new", a.profileForm)
	r.Post("/settings/llm-profiles/new", a.profileForm)
	r.Get("/settings/llm-profiles/{id}/edit", a.profileForm)
	r.Post("/settings/llm-profiles/{id}/edit", a.profileForm)
	r.Post("/settings/llm-profiles/{id}/thinking", a.updateThinking)
	r.Post("/settings/llm-profiles/{id}/default", a.setDefaultProfile)
	r.Post("/settings/llm-profiles/{id}/remove", a.removeProfile)
}

func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

func redirectAdmin(w http.ResponseWriter, r *http.Request, location string) {
	w.Header().Set("Cache-Control", "no-store")
	if isHTMX(r) {
		w.Header().Set("HX-Redirect", location)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (a llmAdmin) render(w http.ResponseWriter, r *http.Request, status int, page templ.Component) {
	var body bytes.Buffer
	if err := page.Render(r.Context(), &body); err != nil {
		a.logger.Error("render admin LLM settings")
		Error(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}

func (a llmAdmin) renderSettings(w http.ResponseWriter, r *http.Request, status int, view pages.SettingsView, fragment templ.Component) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) && fragment != nil {
		a.render(w, r, http.StatusOK, fragment)
		return
	}
	owner := middleware.Principal(r).User.ID
	if a.git != nil {
		if err := a.fillGit(r, &view); err != nil {
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
	}
	if a.llm == nil {
		a.render(w, r, status, pages.Settings(view))
		return
	}
	connections, err := a.llm.ListConnections(r.Context(), owner)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	profiles, err := a.llm.ListProfiles(r.Context(), owner)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	defaultProfile, err := a.llm.DefaultProfile(r.Context(), owner)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	view.LLMAvailable = true
	view.ProviderOptions = providerOptions
	view.Connections = connectionRows(connections)
	view.Profiles = profileRows(profiles, view.Connections, defaultProfile)
	view.LocalOAuth = localOAuth(r)
	view.Saved = highlightID(r)
	if n, err := strconv.Atoi(r.URL.Query().Get("created")); err == nil && n > 0 && n <= 20 {
		view.Created = strconv.Itoa(n)
	}
	a.render(w, r, status, pages.Settings(view))
}

func (a llmAdmin) renderProviders(w http.ResponseWriter, r *http.Request, status int, message string) {
	a.renderSettings(w, r, status, pages.SettingsView{ProviderMessage: message}, nil)
}

func parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if r.ParseForm() != nil {
		Error(w, r, http.StatusBadRequest)
		return false
	}
	return true
}

func highlightID(r *http.Request) string {
	id := r.URL.Query().Get("saved")
	if llm.ValidID(id) {
		return id
	}
	return ""
}

func settingsSection(section string) string {
	return settingsPath + "#" + section
}

func savedPath(section, id string) string {
	return settingsPath + "?saved=" + id + "#" + section
}

func savedProviderPath(id string, created int) string {
	if created > 0 {
		return settingsPath + "?saved=" + id + "&created=" + strconv.Itoa(created) + "#providers"
	}
	return savedPath("providers", id)
}

func connectionLabel(connection llm.ConnectionMetadata) string {
	if connection.Name != "" {
		return connection.Name
	}
	return connection.ID
}

func (a llmAdmin) findConnection(ctx context.Context, owner uuid.UUID, id string) (llm.ConnectionMetadata, error) {
	connections, err := a.llm.ListConnections(ctx, owner)
	if err != nil {
		return llm.ConnectionMetadata{}, err
	}
	for _, c := range connections {
		if c.ID == id {
			return c, nil
		}
	}
	return llm.ConnectionMetadata{}, llm.ErrNotFound
}
