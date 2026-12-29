package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm/providers"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

// providerOptions names every provider by how it bills, because a lab can offer
// both a subscription and an API. Options with SignIn are subscriptions.
var providerOptions = []settingsview.ProviderOption{
	{ID: llm.ProviderChatGPT, Name: "ChatGPT subscription", Method: "Subscription", Logo: providerLogo(llm.ProviderChatGPT), SignIn: "ChatGPT", LocalOnly: true},
	{ID: llm.ProviderClaude, Name: "Claude subscription", Method: "Subscription", Logo: providerLogo(llm.ProviderClaude), SignIn: "Claude"},
	{ID: llm.ProviderAntigravity, Name: "Antigravity subscription", Method: "Subscription", Logo: providerLogo(llm.ProviderAntigravity), SignIn: "Google"},
	{ID: providers.OpenAI, Name: "OpenAI API", Method: "API key", Logo: providerLogo(providers.OpenAI), KeyURL: "https://platform.openai.com/api-keys"},
	{ID: providers.Anthropic, Name: "Anthropic API", Method: "API key", Logo: providerLogo(providers.Anthropic), KeyURL: "https://console.anthropic.com/settings/keys"},
	{ID: providers.Gemini, Name: "Google Gemini API", Method: "API key", Logo: providerLogo(providers.Gemini), KeyURL: "https://aistudio.google.com/apikey"},
	{ID: providers.OpenRouter, Name: "OpenRouter API", Method: "API key", Logo: providerLogo(providers.OpenRouter), KeyURL: "https://openrouter.ai/keys"},
}

func providerOption(id string) (settingsview.ProviderOption, bool) {
	for _, option := range providerOptions {
		if option.ID == id {
			return option, true
		}
	}
	return settingsview.ProviderOption{}, false
}

func connectionRows(connections []llm.ConnectionMetadata) []settingsview.ProviderConnection {
	rows := make([]settingsview.ProviderConnection, 0, len(connections))
	for _, c := range connections {
		name, method, status, warning := c.Provider, "", "Saved", false
		option, ok := providerOption(c.Provider)
		if ok {
			name = option.Name
		}
		switch c.AuthType {
		case llm.AuthAPIKey:
			method = "API key"
		case llm.AuthOAuth, llm.AuthCLI:
			method = "Subscription"
		}
		if option.SignIn != "" {
			status = "Connected"
			if c.NeedsSignIn {
				status, warning = "Reconnect required", true
			}
		}
		if c.EnvironmentManaged {
			status = "Managed by environment"
			if c.Disabled {
				status, warning = "Environment key missing", true
			}
		}
		rows = append(rows, settingsview.ProviderConnection{
			ProviderID: c.Provider, EnvironmentManaged: c.EnvironmentManaged, ID: c.ID, Name: connectionLabel(c), Provider: name, Method: method,
			Status: status, Warning: warning, Disabled: c.Disabled, SignIn: option.SignIn, LocalOnly: option.LocalOnly, Logo: providerLogo(c.Provider),
		})
	}
	slices.SortStableFunc(rows, func(a, b settingsview.ProviderConnection) int {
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
		a.renderLLM(w, r, http.StatusOK, settingsview.LLMView{ProviderEditor: settingsview.ProviderPicker(providerOptions)}, nil)
		return
	}
	option, ok := providerOption(id)
	if !ok {
		Error(w, r, http.StatusBadRequest)
		return
	}
	form := settingsview.ProviderSetup{Provider: option, Action: connectPath, LocalOAuth: localOAuth(r)}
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
	if option.SignIn != "" {
		if option.LocalOnly && !form.LocalOAuth {
			Error(w, r, http.StatusForbidden)
			return
		}
		if err := a.beginSignIn(w, r, option, connectionID, form.Name, providersPath); err != nil {
			form.Error = oauthMessage(option, err)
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
	form := settingsview.ProviderSetup{Provider: option, Name: connectionLabel(c), Replace: true, Action: connectionPath(id, "replace")}
	if r.Method == http.MethodGet {
		a.renderProviderSetup(w, r, http.StatusOK, form)
		return
	}
	if parseForm(w, r) {
		a.saveAPIKey(w, r, form, id, "")
	}
}

func (a llmAdmin) saveAPIKey(w http.ResponseWriter, r *http.Request, form settingsview.ProviderSetup, id, name string) {
	if a.storeAPIKey(r, &form, id, name) {
		redirectAdmin(w, r, savedPath("connection", id))
		return
	}
	a.renderProviderSetup(w, r, http.StatusUnprocessableEntity, form)
}

// storeAPIKey verifies and stores the submitted key. When it cannot, it
// explains why on form and returns false.
func (a llmAdmin) storeAPIKey(r *http.Request, form *settingsview.ProviderSetup, id, name string) bool {
	key := strings.TrimSpace(r.PostForm.Get("api_key"))
	if !llm.ValidToken(key) {
		form.KeyError = "Enter a valid API key."
		return false
	}
	_, err := a.llm.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, llm.APIKeyInput{
		ID: id, Name: name, Provider: form.Provider.ID, Key: key, Replace: form.Replace,
	})
	switch {
	case err == nil:
		return true
	case errors.Is(err, llm.ErrProviderRejected):
		form.KeyError = "The provider rejected this key."
	case errors.Is(err, llm.ErrProviderUnavailable):
		form.Error = "The provider could not verify the key. Try again."
	case errors.Is(err, llm.ErrNotFound):
		form.Error = "This connection was removed or changed."
	default:
		form.Error = "The connection could not be saved."
	}
	return false
}

func (a llmAdmin) renderProviderSetup(w http.ResponseWriter, r *http.Request, status int, form settingsview.ProviderSetup) {
	fragment := settingsview.ProviderSetupForm(form)
	a.renderLLM(w, r, status, settingsview.LLMView{ProviderEditor: settingsview.ProviderSetupEditor(form)}, fragment)
}

func (a llmAdmin) removeProvider(w http.ResponseWriter, r *http.Request) {
	err := a.llm.DeleteConnection(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id"))
	switch {
	case err == nil:
		redirectAdmin(w, r, llmPagePath)
	case errors.Is(err, llm.ErrConnectionInUse):
		a.renderProviders(w, r, http.StatusConflict, "This connection is used by an LLM profile. Change or remove that profile first.")
	case errors.Is(err, llm.ErrConnectionManaged):
		a.renderProviders(w, r, http.StatusConflict, "Remove this key from the server environment and restart.")
	case errors.Is(err, llm.ErrConnectionActive):
		a.renderProviders(w, r, http.StatusConflict, "Sign out of this provider before removing this connection.")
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
