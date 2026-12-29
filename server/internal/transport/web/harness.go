package web

import (
	"net/http"

	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

// harnessDescriptions say what each harness can run, for the default harness
// setting.
var harnessDescriptions = map[string]string{
	session.HarnessOpenCode:    "Runs API key profiles from every supported provider, and can ask before shell commands and edits.",
	session.HarnessCodex:       "Runs OpenAI API key profiles that use the model's default temperature and output limit. Runs commands and edits without asking.",
	session.HarnessClaude:      "Runs Claude subscription and Anthropic API key profiles that use the model's default temperature and output limit, and can ask before shell commands and edits.",
	session.HarnessAntigravity: "Runs Antigravity subscription profiles, and Gemini API key profiles for the models Antigravity offers, that use the model's default temperature and output limit. It can ask before it acts.",
}

// harnessSavedPath is where saving the default harness returns to.
const harnessSavedPath = llmPagePath + "?harness=saved#harness"

// fillHarness adds the default harness setting to the LLM configuration page.
func (a llmAdmin) fillHarness(r *http.Request, view *settingsview.LLMView) error {
	kind, err := a.harness.DefaultHarness(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		return err
	}
	settings := &settingsview.HarnessSettings{Default: kind, Saved: r.URL.Query().Get("harness") == "saved"}
	for _, id := range session.HarnessKinds {
		settings.Options = append(settings.Options, settingsview.HarnessOption{
			ID: id, Name: session.HarnessLabel(id), Description: harnessDescriptions[id],
		})
	}
	view.Harness = settings
	return nil
}

// setDefaultHarness saves the harness the account's new sessions run.
func (a llmAdmin) setDefaultHarness(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	kind := r.PostForm.Get("harness")
	if !session.ValidHarness(kind) {
		Error(w, r, http.StatusBadRequest)
		return
	}
	if err := a.harness.SetDefaultHarness(r.Context(), middleware.Principal(r).User.ID, kind); err != nil {
		a.logger.Errorw("save default harness", "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, harnessSavedPath)
}
