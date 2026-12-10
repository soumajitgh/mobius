package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/providers"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

var providerOptions = []pages.ProviderOption{
	{ID: llm.ProviderChatGPT, Name: "ChatGPT", Method: "OAuth"},
	{ID: providers.OpenAI, Name: "OpenAI Platform", Method: "API key"},
	{ID: providers.Anthropic, Name: "Anthropic", Method: "API key"},
	{ID: providers.Gemini, Name: "Google Gemini", Method: "API key"},
	{ID: providers.OpenRouter, Name: "OpenRouter", Method: "API key"},
}

func providerOption(id string) (pages.ProviderOption, bool) {
	for _, option := range providerOptions {
		if option.ID == id {
			return option, true
		}
	}
	return pages.ProviderOption{}, false
}

func connectionRows(connections []llm.ConnectionMetadata) []pages.ProviderConnection {
	rows := make([]pages.ProviderConnection, 0, len(connections))
	for _, c := range connections {
		name, status := c.Provider, "Saved"
		if option, ok := providerOption(c.Provider); ok {
			name = option.Name
		}
		if c.Provider == llm.ProviderChatGPT {
			status = "Connected"
			if c.NeedsSignIn {
				status = "Reconnect required"
			}
		}
		if c.EnvironmentManaged {
			status = "Managed by environment"
			if c.Disabled {
				status = "Environment key missing"
			}
		}
		rows = append(rows, pages.ProviderConnection{
			ProviderID: c.Provider, EnvironmentManaged: c.EnvironmentManaged, ID: c.ID, Name: connectionLabel(c), Provider: name, Status: status, ChatGPT: c.Provider == llm.ProviderChatGPT,
		})
	}
	slices.SortStableFunc(rows, func(a, b pages.ProviderConnection) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return rows
}

func (a llmAdmin) connect(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("provider")
	if r.Method == http.MethodPost {
		if !parseForm(w, r) {
			return
		}
		id = r.PostForm.Get("provider")
	}
	if id == "" && r.Method == http.MethodGet {
		a.renderSettings(w, r, http.StatusOK, pages.SettingsView{ProviderEditor: pages.ProviderPicker(providerOptions)}, nil)
		return
	}
	option, ok := providerOption(id)
	if !ok {
		Error(w, r, http.StatusBadRequest)
		return
	}
	form := pages.ProviderSetup{Provider: option, Action: connectPath, ChatGPT: id == llm.ProviderChatGPT, LocalOAuth: localOAuth(r)}
	if r.Method == http.MethodGet {
		a.renderProviderSetup(w, r, http.StatusOK, form)
		return
	}
	form.Name = strings.TrimSpace(r.PostForm.Get("name"))
	if !llm.ValidName(form.Name) {
		form.NameError = "Enter a shorter connection name."
		a.renderProviderSetup(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	connectionID := nanoid.New()
	if form.ChatGPT {
		if !form.LocalOAuth {
			Error(w, r, http.StatusForbidden)
			return
		}
		if err := a.beginOAuth(w, r, connectionID, form.Name); err != nil {
			form.Error = oauthMessage(err)
			a.renderProviderSetup(w, r, http.StatusConflict, form)
		}
		return
	}
	a.saveAPIKey(w, r, form, connectionID, form.Name)
}

func (a llmAdmin) replace(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	c, err := a.findConnection(r.Context(), middleware.Principal(r).User.ID, id)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	if c.EnvironmentManaged {
		a.renderProviders(w, r, http.StatusConflict, "Change this key in the server environment and restart.")
		return
	}
	option, ok := providerOption(c.Provider)
	if !ok || c.AuthType != llm.AuthAPIKey {
		Error(w, r, http.StatusNotFound)
		return
	}
	form := pages.ProviderSetup{Provider: option, Name: connectionLabel(c), Replace: true, Action: connectionPath(id, "replace")}
	if r.Method == http.MethodGet {
		a.renderProviderSetup(w, r, http.StatusOK, form)
		return
	}
	if parseForm(w, r) {
		a.saveAPIKey(w, r, form, id, "")
	}
}

func (a llmAdmin) saveAPIKey(w http.ResponseWriter, r *http.Request, form pages.ProviderSetup, id, name string) {
	key := strings.TrimSpace(r.PostForm.Get("api_key"))
	if !llm.ValidToken(key) {
		form.KeyError = "Enter a valid API key."
		a.renderProviderSetup(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	result, err := a.llm.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, llm.APIKeyInput{
		ID: id, Name: name, Provider: form.Provider.ID, Key: key, Replace: form.Replace,
	})
	switch {
	case err == nil:
		path := savedPath("providers", id)
		if result.CreatedProfiles > 0 {
			path = strings.Replace(path, "#", "&created="+strconv.Itoa(result.CreatedProfiles)+"#", 1)
		}
		redirectAdmin(w, r, path)
		return
	case errors.Is(err, llm.ErrProviderRejected):
		form.KeyError = "The provider rejected this key."
	case errors.Is(err, llm.ErrProviderUnavailable):
		form.Error = "The provider could not verify the key. Try again."
	case errors.Is(err, llm.ErrNotFound):
		form.Error = "This connection was removed or changed."
	default:
		form.Error = "The connection could not be saved."
	}
	a.renderProviderSetup(w, r, http.StatusUnprocessableEntity, form)
}

func (a llmAdmin) renderProviderSetup(w http.ResponseWriter, r *http.Request, status int, form pages.ProviderSetup) {
	fragment := pages.ProviderSetupForm(form)
	a.renderSettings(w, r, status, pages.SettingsView{ProviderEditor: pages.ProviderSetupEditor(form)}, fragment)
}

func (a llmAdmin) removeProvider(w http.ResponseWriter, r *http.Request) {
	err := a.llm.DeleteConnection(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id"))
	switch {
	case err == nil:
		redirectAdmin(w, r, settingsSection("providers"))
	case errors.Is(err, llm.ErrConnectionInUse):
		a.renderProviders(w, r, http.StatusConflict, "This connection is used by an LLM profile. Change or remove that profile first.")
	case errors.Is(err, llm.ErrConnectionManaged):
		a.renderProviders(w, r, http.StatusConflict, "Remove this key from the server environment and restart.")
	case errors.Is(err, llm.ErrConnectionActive):
		a.renderProviders(w, r, http.StatusConflict, "Sign out of ChatGPT before removing this connection.")
	default:
		renderLookupError(w, r, err)
	}
}

func connectionPath(id, action string) string {
	return providersPath + "/" + id + "/" + action
}

func renderLookupError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, llm.ErrNotFound) || errors.Is(err, llm.ErrInvalidConnection) || errors.Is(err, llm.ErrInvalidProfile) {
		Error(w, r, http.StatusNotFound)
		return
	}
	Error(w, r, http.StatusServiceUnavailable)
}
