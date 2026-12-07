package admin

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/admin/templates/pages"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/llm"
)

func profileRows(profiles []llm.Profile, connections []pages.ProviderConnection) []pages.ProfileRow {
	labels := make(map[string]string, len(connections))
	for _, connection := range connections {
		labels[connection.ID] = connection.Name + " · " + connection.Provider
	}
	slices.SortStableFunc(profiles, func(a, b llm.Profile) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	rows := make([]pages.ProfileRow, 0, len(profiles))
	for _, profile := range profiles {
		rows = append(rows, pages.ProfileRow{ID: profile.ID, Name: profile.Name, Model: profile.Model, Connection: labels[profile.ConnectionID]})
	}
	return rows
}

func (a llmAdmin) profileForm(w http.ResponseWriter, r *http.Request) {
	owner := middleware.Principal(r).User.ID
	id := chi.URLParam(r, "id")
	form := pages.ProfileSetup{Action: profilesPath + "/new"}
	if id != "" {
		p, err := a.llm.GetProfile(r.Context(), owner, id)
		if err != nil {
			renderLookupError(w, r, err)
			return
		}
		form = pages.ProfileSetup{
			Action: profilesPath + "/" + id + "/edit", Editing: true,
			Name: p.Name, Connection: p.ConnectionID, Model: p.Model,
		}
		if p.Temperature != nil {
			form.Temperature = strconv.FormatFloat(*p.Temperature, 'f', -1, 64)
		}
		if p.MaxOutputTokens != 0 {
			form.MaxTokens = strconv.Itoa(p.MaxOutputTokens)
		}
	}
	connections, err := a.llm.ListConnections(r.Context(), owner)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	form.Connections = connectionRows(connections)
	if r.Method == http.MethodGet {
		a.renderProfileForm(w, r, http.StatusOK, form)
		return
	}
	if !parseForm(w, r) {
		return
	}
	if id == "" {
		id = uuid.NewString()
	}
	profile, valid := parseProfile(r, id, &form)
	if !valid {
		a.renderProfileForm(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	save := a.llm.SaveProfile
	if form.Editing {
		save = a.llm.UpdateProfile
	}
	err = save(r.Context(), owner, profile)
	if err == nil {
		redirectAdmin(w, r, savedPath("llm-profiles", id))
		return
	}
	if errors.Is(err, llm.ErrNotFound) {
		form.Error = "This profile or its connection changed. Reload and try again."
	} else {
		form.Error = "The LLM profile could not be saved."
	}
	a.renderProfileForm(w, r, http.StatusUnprocessableEntity, form)
}

func parseProfile(r *http.Request, id string, form *pages.ProfileSetup) (llm.Profile, bool) {
	form.Name = strings.TrimSpace(r.PostForm.Get("name"))
	form.Connection = r.PostForm.Get("connection")
	form.Model = strings.TrimSpace(r.PostForm.Get("model"))
	form.Temperature = strings.TrimSpace(r.PostForm.Get("temperature"))
	form.MaxTokens = strings.TrimSpace(r.PostForm.Get("max_tokens"))
	form.Fields = make(map[string]string)
	p := llm.Profile{ID: id, Name: form.Name, ConnectionID: form.Connection, Model: form.Model}
	if !llm.ValidName(p.Name) {
		form.Fields["name"] = "Enter a shorter profile name."
	}
	if !slices.ContainsFunc(form.Connections, func(c pages.ProviderConnection) bool { return c.ID == p.ConnectionID }) {
		form.Fields["connection"] = "Choose a saved connection."
	}
	if !llm.ValidModelID(p.Model) {
		form.Fields["model"] = "Enter the model ID from your provider."
	}
	if form.Temperature != "" {
		temp, err := strconv.ParseFloat(form.Temperature, 64)
		if err != nil || !(temp >= 0 && temp <= 2) {
			form.Fields["temperature"] = "Enter a number from 0 to 2."
		} else {
			p.Temperature = &temp
		}
	}
	if form.MaxTokens != "" {
		count, err := strconv.Atoi(form.MaxTokens)
		if err != nil || count < 1 {
			form.Fields["max_tokens"] = "Enter a positive whole number."
		} else {
			p.MaxOutputTokens = count
		}
	}
	return p, len(form.Fields) == 0
}

func (a llmAdmin) renderProfileForm(w http.ResponseWriter, r *http.Request, status int, form pages.ProfileSetup) {
	var view pages.SettingsView
	if len(form.Connections) > 0 {
		view.ProfileEditor = pages.ProfileSetupEditor(form)
	}
	a.renderSettings(w, r, status, view, pages.ProfileSetupForm(form))
}

func (a llmAdmin) removeProfile(w http.ResponseWriter, r *http.Request) {
	err := a.llm.DeleteProfile(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id"))
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	redirectAdmin(w, r, settingsSection("llm-profiles"))
}
