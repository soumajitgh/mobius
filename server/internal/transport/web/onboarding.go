package web

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

// onboardingRoutes serve the steps after account creation. The forms
// middleware requires an administrator and closes them once setup completes.
func (a llmAdmin) onboardingRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/onboarding/git", a.gitOnboarding)
	if a.git != nil {
		r.With(limit).Post("/onboarding/git", a.connectGitOnboarding)
	}
	r.Get("/onboarding/llm", a.llmOnboarding)
	if a.llm != nil {
		r.With(limit).Post("/onboarding/llm", a.connectLLMOnboarding)
		r.Get("/onboarding/llm/oauth/{attempt}", a.oauthStatus)
		r.Get("/onboarding/llm/oauth/{attempt}/open", a.openSignIn)
		r.With(limit).Post("/onboarding/llm/oauth/{attempt}/code", a.submitSignInCode)
		r.Post("/onboarding/llm/oauth/{attempt}/cancel", a.cancelOAuth)
	}
	r.Post("/onboarding/complete", a.completeOnboarding)
}

// gitOnboarding lists the providers, or shows the form for the one selected.
func (a llmAdmin) gitOnboarding(w http.ResponseWriter, r *http.Request) {
	step := settingsview.OnboardingStep{Number: 2, Title: "Set up a Git connection", DocsURL: settingsview.GitGuideURL, Next: onboardingLLMPath}
	if a.git == nil {
		a.render(w, r, http.StatusOK, settingsview.OnboardingStepPage(step))
		return
	}
	options := a.gitOptions()
	if option, ok := gitOption(options, gitQueryKind(r, "provider")); ok {
		a.render(w, r, http.StatusOK, settingsview.GitOnboardingForm(settingsview.GitProviderSetup{Provider: option}))
		return
	}
	connections, err := a.git.Connections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	rows := gitRows(options, connections, time.Now())
	step.Connected = len(rows) > 0
	for _, option := range options {
		p := settingsview.OnboardingProvider{ID: option.ID, Name: option.Name}
		if option.Available {
			p.Href = onboardingGitPath + "?provider=" + option.ID
		} else {
			p.Unavailable = "Coming soon"
		}
		for _, row := range rows {
			if row.ID != option.ID {
				continue
			}
			p.Status, p.Warning = row.Status, row.Warning
			if row.Login != "" {
				p.Account = "@" + row.Login
			}
			// A token with a problem can be replaced here, unless the
			// environment sets it.
			if row.Managed || !row.Warning {
				p.Href = ""
			}
		}
		step.Providers = append(step.Providers, p)
	}
	a.render(w, r, http.StatusOK, settingsview.OnboardingStepPage(step))
}

func (a llmAdmin) connectGitOnboarding(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	option, ok := gitOption(a.gitOptions(), r.PostForm.Get("provider"))
	if !ok {
		Error(w, r, http.StatusBadRequest)
		return
	}
	form := settingsview.GitProviderSetup{Provider: option}
	if !a.saveGitConnection(r, middleware.Principal(r).User.ID, option, &form) {
		a.render(w, r, http.StatusUnprocessableEntity, settingsview.GitOnboardingForm(form))
		return
	}
	redirectAdmin(w, r, onboardingGitPath)
}

// llmOnboarding lists the providers, or shows the form for the one selected.
func (a llmAdmin) llmOnboarding(w http.ResponseWriter, r *http.Request) {
	step := settingsview.OnboardingStep{Number: 3, Title: "Set up an LLM connection", DocsURL: settingsview.LLMGuideURL}
	if a.llm == nil {
		a.render(w, r, http.StatusOK, settingsview.OnboardingStepPage(step))
		return
	}
	local := localOAuth(r)
	if option, ok := providerOption(r.URL.Query().Get("provider")); ok && (local || !option.LocalOnly) {
		a.render(w, r, http.StatusOK, settingsview.LLMOnboardingForm(settingsview.ProviderSetup{Provider: option}))
		return
	}
	connections, err := a.llm.ListConnections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	rows := connectionRows(connections)
	step.Connected = len(rows) > 0
	for _, option := range providerOptions {
		p := settingsview.OnboardingProvider{ID: option.ID, Name: option.Name, Logo: option.Logo, Subscription: option.SignIn != "", Href: onboardingLLMPath + "?provider=" + option.ID}
		if option.LocalOnly && !local {
			p.Href, p.Unavailable = "", "Local server only"
		}
		for _, row := range rows {
			if row.ProviderID == option.ID {
				p.Href, p.Unavailable = "", ""
				p.Status, p.Warning = row.Status, row.Warning
				break
			}
		}
		step.Providers = append(step.Providers, p)
	}
	a.render(w, r, http.StatusOK, settingsview.OnboardingStepPage(step))
}

func (a llmAdmin) connectLLMOnboarding(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	option, ok := providerOption(r.PostForm.Get("provider"))
	if !ok {
		Error(w, r, http.StatusBadRequest)
		return
	}
	form := settingsview.ProviderSetup{Provider: option}
	if option.SignIn != "" {
		if option.LocalOnly && !localOAuth(r) {
			Error(w, r, http.StatusForbidden)
			return
		}
		if err := a.beginSignIn(w, r, option, nanoid.New(), option.Name, onboardingLLMPath); err != nil {
			form.Error = oauthMessage(option, err)
			a.render(w, r, http.StatusConflict, settingsview.LLMOnboardingForm(form))
		}
		return
	}
	if !a.storeAPIKey(r, &form, nanoid.New(), option.Name) {
		a.render(w, r, http.StatusUnprocessableEntity, settingsview.LLMOnboardingForm(form))
		return
	}
	redirectAdmin(w, r, onboardingLLMPath)
}

func (a llmAdmin) completeOnboarding(w http.ResponseWriter, r *http.Request) {
	if err := a.identity.CompleteOnboarding(r.Context()); err != nil {
		a.logger.Errorw("complete onboarding", "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, "/web/")
}
