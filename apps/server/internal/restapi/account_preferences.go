package restapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"go.uber.org/zap"
)

// PreferencesDependencies bundles the optional services backing
// GET/PATCH /api/v1/account/preferences.
type PreferencesDependencies struct {
	Harness interface {
		DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
		SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
	}
	Tasks interface {
		TaskMode(ctx context.Context, owner uuid.UUID) (string, error)
		SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error
	}
	LLM    *llm.Service
	Git    GitService
	Logger *zap.SugaredLogger
}

func (h accountHandlers) registerPreferences(reads, writes Group) {
	register(reads, operation{
		ID: "getAccountPreferences", Method: http.MethodGet, Path: "/api/v1/account/preferences", Tag: "Account",
		Summary: "Get account preferences",
		Description: "Returns the signed-in account's defaults for new sessions, Git operations and queued task " +
			"parallelism.",
		Returns: "Current account preferences.",
	}, h.getPreferences)
	register(writes, operation{
		ID: "updateAccountPreferences", Method: http.MethodPatch, Path: "/api/v1/account/preferences", Tag: "Account",
		Summary: "Update account preferences",
		Description: "Partially updates the account's default harness, default LLM profile, default Git connection or " +
			"task queue mode. Update default_profile_id separately because profiles use independent storage.",
		Returns: "Updated account preferences.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.updatePreferences)
}

func (h accountHandlers) readPreferences(ctx context.Context, owner uuid.UUID) (AccountPreferences, error) {
	out := AccountPreferences{
		DefaultHarness: SessionHarness(session.DefaultHarness),
		TaskMode:       TaskModeAuto,
	}
	if h.prefs.Harness != nil {
		kind, err := h.prefs.Harness.DefaultHarness(ctx, owner)
		if err != nil {
			return out, err
		}
		if kind != "" {
			out.DefaultHarness = SessionHarness(kind)
		}
	}
	if h.prefs.LLM != nil {
		if id, err := h.prefs.LLM.DefaultProfile(ctx, owner); err == nil && id != "" {
			out.DefaultProfileId = &id
		}
	}
	if h.prefs.Git != nil {
		connections, err := h.prefs.Git.Connections(ctx, owner)
		if err != nil {
			return out, err
		}
		for _, c := range connections {
			if c.Default && c.Status != gitprovider.StatusInvalid {
				p := c.ID
				out.DefaultGitConnectionID = &p
				break
			}
		}
	}
	if h.prefs.Tasks != nil {
		mode, err := h.prefs.Tasks.TaskMode(ctx, owner)
		if err != nil {
			return out, err
		}
		if mode != "" {
			out.TaskMode = TaskMode(mode)
		}
	}
	return out, nil
}

func (h accountHandlers) getPreferences(ctx context.Context, _ *noInput) (*response[AccountPreferences], error) {
	prefs, err := h.readPreferences(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("read account preferences", "error", err)
		}
		return nil, problem(http.StatusInternalServerError, "internal_error")
	}
	return respond(prefs), nil
}

var connectionIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,36}$`)

func (h accountHandlers) updatePreferences(ctx context.Context, in *bodyInput[UpdateAccountPreferencesInput]) (*response[AccountPreferences], error) {
	input := in.Body
	fields := fieldErrors{}
	if input.DefaultHarness != nil && !session.ValidHarness(string(*input.DefaultHarness)) {
		fields["default_harness"] = "invalid"
	}
	if input.TaskMode != nil && !input.TaskMode.Valid() {
		fields["task_mode"] = "invalid"
	}
	var gitConnectionID string
	if input.DefaultGitConnectionID != nil {
		gitConnectionID = strings.TrimSpace(*input.DefaultGitConnectionID)
		if !connectionIDPattern.MatchString(gitConnectionID) {
			fields["default_git_connection_id"] = "invalid"
		}
	}
	var profileID string
	if input.DefaultProfileId != nil {
		profileID = strings.TrimSpace(*input.DefaultProfileId)
		if !llm.ValidID(profileID) {
			fields["default_profile_id"] = "invalid"
		}
	}
	if input.DefaultProfileId != nil && (input.DefaultHarness != nil || input.TaskMode != nil || input.DefaultGitConnectionID != nil) {
		fields["default_profile_id"] = "separate_request"
	}
	if len(fields) > 0 {
		return nil, invalid(fields)
	}

	owner := middleware.PrincipalFrom(ctx).User.ID

	var harness, mode string
	if input.DefaultHarness != nil {
		harness = string(*input.DefaultHarness)
	}
	if input.TaskMode != nil {
		mode = string(*input.TaskMode)
	}
	if (harness != "" && mode != "") || (gitConnectionID != "" && (harness != "" || mode != "")) {
		store, ok := h.prefs.Harness.(interface {
			SavePreferences(context.Context, uuid.UUID, string, string, string) error
		})
		if !ok {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if gitConnectionID != "" {
			if h.prefs.Git == nil {
				return nil, problem(http.StatusServiceUnavailable, "unavailable")
			}
			list, err := h.prefs.Git.Connections(ctx, owner)
			if err != nil {
				return nil, problem(http.StatusInternalServerError, "internal_error")
			}
			if !slices.ContainsFunc(list, func(c gitprovider.Connection) bool { return c.ID == gitConnectionID && c.Usable(time.Now()) }) {
				return nil, problem(http.StatusNotFound, "not_found")
			}
		}
		if err := store.SavePreferences(ctx, owner, harness, gitConnectionID, mode); err != nil {
			if errors.Is(err, session.ErrNotFound) {
				return nil, problem(http.StatusNotFound, "not_found")
			}
			return nil, problem(http.StatusInternalServerError, "internal_error")
		}
		return h.getPreferences(ctx, &noInput{})
	}
	if input.DefaultHarness != nil {
		if h.prefs.Harness == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.prefs.Harness.SetDefaultHarness(ctx, owner, string(*input.DefaultHarness)); err != nil {
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("save default harness", "error", err)
			}
			return nil, problem(http.StatusInternalServerError, "internal_error")
		}
	}
	if input.DefaultProfileId != nil {
		if h.prefs.LLM == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		err := h.prefs.LLM.SetDefaultProfile(ctx, owner, profileID)
		switch {
		case err == nil:
		case errors.Is(err, llm.ErrInvalidProfile):
			return nil, invalid(fieldErrors{"default_profile_id": "invalid"})
		case errors.Is(err, llm.ErrNotFound):
			return nil, problem(http.StatusNotFound, "not_found")
		default:
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set default llm profile", "error", err)
			}
			return nil, problem(http.StatusInternalServerError, "internal_error")
		}
	}
	if input.DefaultGitConnectionID != nil {
		if h.prefs.Git == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.prefs.Git.SetDefaultConnection(ctx, owner, gitConnectionID); err != nil {
			return nil, failGit(h.prefs.Logger, gitConnectionID, err)
		}
	}
	if input.TaskMode != nil {
		if h.prefs.Tasks == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.prefs.Tasks.SetTaskMode(ctx, owner, string(*input.TaskMode)); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				return nil, invalid(fieldErrors{"task_mode": "invalid"})
			}
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set task mode", "error", err)
			}
			return nil, problem(http.StatusInternalServerError, "internal_error")
		}
	}

	updated, err := h.readPreferences(ctx, owner)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("reload account preferences", "error", err)
		}
		return nil, problem(http.StatusInternalServerError, "internal_error")
	}
	return respond(updated), nil
}
