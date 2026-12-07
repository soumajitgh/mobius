package admin

import (
	"bytes"
	"context"
	"net/http"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"go.uber.org/zap"
)

const (
	providersPath = "/admin/providers"
	connectPath   = providersPath + "/connect"
	profilesPath  = "/admin/llm-profiles"
)

type llmAdmin struct {
	llm      *llm.Service
	identity *identity.Service
	oauth    *oauthAttempts
	logger   *zap.SugaredLogger
}

func llmRoutes(ctx context.Context, r chi.Router, service *llm.Service, ids *identity.Service, limit func(http.Handler) http.Handler, logger *zap.SugaredLogger) *oauthAttempts {
	a := llmAdmin{llm: service, identity: ids, oauth: newOAuthAttempts(ctx), logger: logger}
	r.Get("/providers", a.providers)
	r.Get("/providers/connect", a.connect)
	r.With(limit).Post("/providers/connect", a.connect)
	r.Get("/providers/{id}/replace", a.replace)
	r.With(limit).Post("/providers/{id}/replace", a.replace)
	r.Post("/providers/{id}/remove", a.removeProvider)
	r.With(limit).Post("/providers/{id}/reconnect", a.reconnect)
	r.With(limit).Post("/providers/{id}/signout", a.signOutChatGPT)
	r.Get("/providers/oauth/{attempt}", a.oauthStatus)
	r.Post("/providers/oauth/{attempt}/cancel", a.cancelOAuth)

	r.Get("/llm-profiles", a.profiles)
	r.Get("/llm-profiles/new", a.profileForm)
	r.Post("/llm-profiles/new", a.profileForm)
	r.Get("/llm-profiles/{id}/edit", a.profileForm)
	r.Post("/llm-profiles/{id}/edit", a.profileForm)
	r.Post("/llm-profiles/{id}/remove", a.removeProfile)
	return a.oauth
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

func (a llmAdmin) render(w http.ResponseWriter, r *http.Request, status int, page, fragment templ.Component) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) && fragment != nil {
		page, status = fragment, http.StatusOK
	}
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

func savedPath(path string, id string) string {
	return path + "?saved=" + id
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
