package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

// profileGroups puts each profile under its connection, keeping connections
// in order and listing connections without profiles too. Profiles whose
// connection is gone come last, in a group of their own. The default profile
// leads its group.
func profileGroups(profiles []llm.Profile, connections []pages.ProviderConnection, defaultID string) []pages.ProviderGroup {
	groups := make([]pages.ProviderGroup, len(connections))
	index := make(map[string]int, len(connections))
	for i, connection := range connections {
		groups[i].Connection = connection
		index[connection.ID] = i
	}
	slices.SortStableFunc(profiles, func(a, b llm.Profile) int {
		if a.ID == defaultID || b.ID == defaultID {
			return boolOrder(a.ID == defaultID, b.ID == defaultID)
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	var orphans pages.ProviderGroup
	for _, profile := range profiles {
		i, ok := index[profile.ConnectionID]
		var connection pages.ProviderConnection
		if ok {
			connection = connections[i]
		}
		logo := modelLogo(connection.ProviderID, profile.Model)
		row := pages.ProfileRow{
			ID: profile.ID, Name: profile.Name, Model: profile.Model, ConnectionID: profile.ConnectionID,
			Connection: connection.Name, Default: profile.ID == defaultID, Logo: logo, Lab: logo.Name,
			Thinking: profile.Thinking, Levels: append([]string{""}, llm.ThinkingLevels(connection.ProviderID, profile.Model)...),
		}
		if ok {
			groups[i].Profiles = append(groups[i].Profiles, row)
		} else {
			orphans.Profiles = append(orphans.Profiles, row)
		}
	}
	if len(orphans.Profiles) > 0 {
		groups = append(groups, orphans)
	}
	return groups
}

// boolOrder sorts true before false.
func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// formLevels lists the thinking levels a profile form offers for its model,
// after a blank for the provider's default.
func formLevels(form pages.ProfileSetup) []string {
	for _, c := range form.Connections {
		if c.ID == form.Connection && form.Model != "" {
			return append([]string{""}, llm.ThinkingLevels(c.ProviderID, form.Model)...)
		}
	}
	return []string{""}
}

func (a llmAdmin) profileForm(w http.ResponseWriter, r *http.Request) {
	owner := middleware.Principal(r).User.ID
	id := chi.URLParam(r, "id")
	form := pages.ProfileSetup{Action: profilesPath + "/new"}
	profileExists := id != ""
	var profile llm.Profile
	if profileExists {
		p, err := a.llm.GetProfile(r.Context(), owner, id)
		if err != nil {
			renderLookupError(w, r, err)
			return
		}
		profile = p
		form = pages.ProfileSetup{Action: profilesPath + "/" + id + "/edit", Connection: p.ConnectionID, Model: p.Model, Thinking: p.Thinking}
	}
	connections, err := a.llm.ListConnections(r.Context(), owner)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	form.Connections = connectionRows(connections)
	if !profileExists {
		// Add profile on a connection's card starts with that connection.
		for _, c := range form.Connections {
			if c.ID == r.URL.Query().Get("connection") && !c.Disabled {
				form.Connection = c.ID
			}
		}
	}
	if r.Method == http.MethodGet {
		a.renderProfileForm(w, r, http.StatusOK, form)
		return
	}
	if !parseForm(w, r) {
		return
	}
	if id == "" {
		id = nanoid.New()
	}
	form.Connection = r.PostForm.Get("connection")
	form.Model = strings.TrimSpace(r.PostForm.Get("model"))
	form.Thinking = r.PostForm.Get("thinking")
	form.Fields = map[string]string{}
	var provider string
	for _, c := range connections {
		if c.ID == form.Connection && !c.Disabled {
			provider = c.Provider
			break
		}
	}
	if provider == "" {
		form.Fields["connection"] = "Choose an available connection."
	}
	if !llm.ValidModelID(form.Model) {
		form.Fields["model"] = "Choose or enter a model ID."
	}
	if form.Thinking != "" && !slices.Contains(llm.ThinkingLevels(provider, form.Model), form.Thinking) {
		form.Fields["thinking"] = "Choose a supported thinking level."
	}
	if len(form.Fields) > 0 {
		a.renderProfileForm(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	if profile.Name == "" || profile.Name == profile.Model {
		profile.Name = form.Model
	}
	profile.ID = id
	if profile.ConnectionID != form.Connection || profile.Model != form.Model {
		profile.Temperature = nil
		profile.MaxOutputTokens = 0
	}
	if form.Thinking != "" {
		profile.Temperature = nil
	}
	profile.ConnectionID = form.Connection
	profile.Model = form.Model
	profile.Thinking = form.Thinking
	save := a.llm.SaveProfile
	if profileExists {
		save = a.llm.UpdateProfile
	}
	err = save(r.Context(), owner, profile)
	if err == nil {
		redirectAdmin(w, r, savedPath("profile", id))
		return
	}
	if errors.Is(err, llm.ErrNotFound) {
		form.Error = "This profile or its connection changed. Reload and try again."
	} else {
		form.Error = "The LLM profile could not be saved."
	}
	a.renderProfileForm(w, r, http.StatusUnprocessableEntity, form)
}

func (a llmAdmin) profileModels(w http.ResponseWriter, r *http.Request) {
	provider, models, err := a.llm.ConnectionModels(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id"))
	if provider == "" {
		renderLookupError(w, r, err)
		return
	}
	levels := map[string][]string{}
	for _, model := range models {
		levels[model] = llm.ThinkingLevels(provider, model)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Models  map[string][]string `json:"models"`
		Partial bool                `json:"partial"`
	}{levels, err != nil})
}
func (a llmAdmin) renderProfileForm(w http.ResponseWriter, r *http.Request, status int, form pages.ProfileSetup) {
	form.Levels = formLevels(form)
	var view pages.LLMView
	if len(form.Connections) > 0 {
		view.ProfileEditor = pages.ProfileSetupEditor(form)
	}
	a.renderLLM(w, r, status, view, pages.ProfileSetupForm(form))
}

func (a llmAdmin) setDefaultProfile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := a.llm.SetDefaultProfile(r.Context(), middleware.Principal(r).User.ID, id); err != nil {
		renderLookupError(w, r, err)
		return
	}
	redirectAdmin(w, r, savedPath("profile", id))
}

func (a llmAdmin) removeProfile(w http.ResponseWriter, r *http.Request) {
	err := a.llm.DeleteProfile(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id"))
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	redirectAdmin(w, r, llmPagePath)
}

func (a llmAdmin) updateThinking(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	index, err := strconv.Atoi(r.PostForm.Get("level"))
	if err != nil {
		Error(w, r, http.StatusBadRequest)
		return
	}
	id := chi.URLParam(r, "id")
	err = a.llm.SetThinking(r.Context(), middleware.Principal(r).User.ID, id, r.PostForm.Get("model"), index)
	if errors.Is(err, llm.ErrInvalidProfile) {
		Error(w, r, http.StatusUnprocessableEntity)
		return
	}
	if errors.Is(err, llm.ErrConnectionConflict) {
		Error(w, r, http.StatusConflict)
		return
	}
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	redirectAdmin(w, r, savedPath("profile", id))
}
