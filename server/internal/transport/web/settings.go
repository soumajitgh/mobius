package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

func (a llmAdmin) renderSettings(w http.ResponseWriter, r *http.Request, status int, view settingsview.SettingsView) {
	owner := middleware.Principal(r).User.ID
	view.GitSummary, view.LLMSummary = "Unavailable", "Unavailable"
	if a.git != nil {
		if connections, err := a.git.Connections(r.Context(), owner); err == nil {
			view.GitSummary = connectedSummary(len(connections))
		} else if a.logger != nil {
			a.logger.Warnw("count Git providers for settings", "error", err)
		}
	}
	if a.llm != nil {
		if connections, err := a.llm.ListConnections(r.Context(), owner); err == nil {
			view.LLMSummary = connectedSummary(len(connections))
		} else if a.logger != nil {
			a.logger.Warnw("count LLM providers for settings", "error", err)
		}
	}
	a.render(w, r, status, settingsview.Settings(view))
}

// connectedSummary is what the settings list shows beside a provider page.
func connectedSummary(n int) string {
	if n == 0 {
		return "Not connected"
	}
	return fmt.Sprintf("%d connected", n)
}

func (a llmAdmin) settingsPage(w http.ResponseWriter, r *http.Request) {
	user := middleware.Principal(r).User
	a.renderSettings(w, r, http.StatusOK, settingsview.SettingsView{
		SavedName:      user.Name,
		EditAccount:    r.URL.Query().Get("edit") == "account",
		Name:           user.Name,
		Email:          user.Email,
		GitAuthorName:  user.GitAuthorName,
		GitAuthorEmail: user.GitAuthorEmail,
		Saved:          r.URL.Query().Get("saved") == "1",
	})
}

func (a llmAdmin) updateAccountSettings(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	user := middleware.Principal(r).User
	name := strings.TrimSpace(r.PostForm.Get("name"))
	gitName := strings.TrimSpace(r.PostForm.Get("git_author_name"))
	gitEmail := strings.TrimSpace(r.PostForm.Get("git_author_email"))

	view := settingsview.SettingsView{
		SavedName:      user.Name,
		EditAccount:    true,
		Name:           name,
		Email:          user.Email,
		GitAuthorName:  gitName,
		GitAuthorEmail: gitEmail,
	}
	if a.identity == nil {
		view.Error = "Account updates are unavailable on this server."
		a.renderSettings(w, r, http.StatusServiceUnavailable, view)
		return
	}

	err := a.identity.Update(r.Context(), user.ID, identity.UpdateAccountInput{
		Name:           &name,
		GitAuthorName:  &gitName,
		GitAuthorEmail: &gitEmail,
	})
	if err == nil {
		redirectAdmin(w, r, settingsPath+"?saved=1#account")
		return
	}

	var fields identity.Fields
	if errors.As(err, &fields) {
		if fields["name"] != "" {
			view.NameError = "Enter a name between 2 and 100 characters."
		}
		if fields["git_author_name"] != "" {
			view.GitNameError = "Enter up to 100 valid characters."
		}
		if fields["git_author_email"] != "" {
			view.GitEmailError = "Enter a valid email address or leave blank."
		}
		if view.NameError == "" && view.GitNameError == "" && view.GitEmailError == "" {
			view.Error = "Check the highlighted fields."
		}
		a.renderSettings(w, r, http.StatusUnprocessableEntity, view)
		return
	}
	a.logger.Errorw("update account settings", "error", err)
	view.Error = "Could not save account settings. Try again."
	a.renderSettings(w, r, http.StatusServiceUnavailable, view)
}
