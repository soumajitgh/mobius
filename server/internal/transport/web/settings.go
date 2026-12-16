package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

func (a llmAdmin) renderMoreSettings(w http.ResponseWriter, r *http.Request, status int, view settingsview.MoreSettingsView) {
	a.render(w, r, status, settingsview.MoreSettings(view))
}

func (a llmAdmin) moreSettings(w http.ResponseWriter, r *http.Request) {
	user := middleware.Principal(r).User
	a.renderMoreSettings(w, r, http.StatusOK, settingsview.MoreSettingsView{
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

	view := settingsview.MoreSettingsView{
		Name:           name,
		Email:          user.Email,
		GitAuthorName:  gitName,
		GitAuthorEmail: gitEmail,
	}
	if a.identity == nil {
		view.Error = "Account updates are unavailable on this server."
		a.renderMoreSettings(w, r, http.StatusServiceUnavailable, view)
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
		a.renderMoreSettings(w, r, http.StatusUnprocessableEntity, view)
		return
	}
	a.logger.Errorw("update account settings", "error", err)
	view.Error = "Could not save account settings. Try again."
	a.renderMoreSettings(w, r, http.StatusServiceUnavailable, view)
}
