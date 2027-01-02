package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"go.uber.org/zap"
)

// GitPreferences is the Git connection subset needed by account preferences.
type GitPreferences interface {
	Connections(ctx context.Context, owner uuid.UUID) ([]gitprovider.Connection, error)
	SetDefaultConnection(ctx context.Context, owner uuid.UUID, id string) error
}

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
	Git    GitPreferences
	Logger *zap.SugaredLogger
}

func (h accountHandlers) registerPreferences(reads, writes httpkit.Group) {
	httpkit.Register(reads, httpkit.Operation{
		ID: "getAccountPreferences", Method: http.MethodGet, Path: "/api/v1/account/preferences", Tag: "Account",
		Summary: "Get account preferences",
		Description: "Returns the signed-in account's defaults for new sessions, Git operations and queued task " +
			"parallelism.",
		Returns: "Current account preferences.",
	}, h.getPreferences)
	httpkit.Register(writes, httpkit.Operation{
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
		DefaultHarness: httpkit.SessionHarness(session.DefaultHarness),
		TaskMode:       httpkit.TaskModeAuto,
	}
	if h.prefs.Harness != nil {
		kind, err := h.prefs.Harness.DefaultHarness(ctx, owner)
		if err != nil {
			return out, err
		}
		if kind != "" {
			out.DefaultHarness = httpkit.SessionHarness(kind)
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
			out.TaskMode = httpkit.TaskMode(mode)
		}
	}
	return out, nil
}

func (h accountHandlers) getPreferences(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[AccountPreferences], error) {
	prefs, err := h.readPreferences(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("read account preferences", "error", err)
		}
		return nil, httpkit.FailureInternalError.Problem()
	}
	return httpkit.Respond(prefs), nil
}

var connectionIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,36}$`)

func (h accountHandlers) updatePreferences(ctx context.Context, in *httpkit.BodyInput[UpdateAccountPreferencesInput]) (*httpkit.Response[AccountPreferences], error) {
	input := in.Body
	fields := httpkit.FieldErrors{}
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
		return nil, httpkit.Invalid(fields)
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
			return nil, httpkit.FailureUnavailable.Problem()
		}
		if gitConnectionID != "" {
			if h.prefs.Git == nil {
				return nil, httpkit.FailureUnavailable.Problem()
			}
			list, err := h.prefs.Git.Connections(ctx, owner)
			if err != nil {
				return nil, httpkit.FailureInternalError.Problem()
			}
			if !slices.ContainsFunc(list, func(c gitprovider.Connection) bool { return c.ID == gitConnectionID && c.Usable(time.Now()) }) {
				return nil, httpkit.FailureNotFound.Problem()
			}
		}
		if err := store.SavePreferences(ctx, owner, harness, gitConnectionID, mode); err != nil {
			if errors.Is(err, session.ErrNotFound) {
				return nil, httpkit.FailureNotFound.Problem()
			}
			return nil, httpkit.FailureInternalError.Problem()
		}
		return h.getPreferences(ctx, &httpkit.NoInput{})
	}
	if input.DefaultHarness != nil {
		if h.prefs.Harness == nil {
			return nil, httpkit.FailureUnavailable.Problem()
		}
		if err := h.prefs.Harness.SetDefaultHarness(ctx, owner, string(*input.DefaultHarness)); err != nil {
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("save default harness", "error", err)
			}
			return nil, httpkit.FailureInternalError.Problem()
		}
	}
	if input.DefaultProfileId != nil {
		if h.prefs.LLM == nil {
			return nil, httpkit.FailureUnavailable.Problem()
		}
		err := h.prefs.LLM.SetDefaultProfile(ctx, owner, profileID)
		switch {
		case err == nil:
		case errors.Is(err, llm.ErrInvalidProfile):
			return nil, httpkit.Invalid(httpkit.FieldErrors{"default_profile_id": "invalid"})
		case errors.Is(err, llm.ErrNotFound):
			return nil, httpkit.FailureNotFound.Problem()
		default:
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set default llm profile", "error", err)
			}
			return nil, httpkit.FailureInternalError.Problem()
		}
	}
	if input.DefaultGitConnectionID != nil {
		if h.prefs.Git == nil {
			return nil, httpkit.FailureUnavailable.Problem()
		}
		if err := h.prefs.Git.SetDefaultConnection(ctx, owner, gitConnectionID); err != nil {
			return nil, failGitPref(h.prefs.Logger, gitConnectionID, err)
		}
	}
	if input.TaskMode != nil {
		if h.prefs.Tasks == nil {
			return nil, httpkit.FailureUnavailable.Problem()
		}
		if err := h.prefs.Tasks.SetTaskMode(ctx, owner, string(*input.TaskMode)); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				return nil, httpkit.Invalid(httpkit.FieldErrors{"task_mode": "invalid"})
			}
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set task mode", "error", err)
			}
			return nil, httpkit.FailureInternalError.Problem()
		}
	}

	updated, err := h.readPreferences(ctx, owner)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("reload account preferences", "error", err)
		}
		return nil, httpkit.FailureInternalError.Problem()
	}
	return httpkit.Respond(updated), nil
}

func failGitPref(logger *zap.SugaredLogger, kind string, err error) error {
	switch {
	case errors.Is(err, gitprovider.ErrUnavailableConnection), errors.Is(err, gitprovider.ErrUnsupported):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, gitprovider.ErrNotConnected):
		return httpkit.FailureGitProviderNotConnected.Problem()
	case errors.Is(err, gitprovider.ErrRejected), errors.Is(err, gitprovider.ErrInvalidToken),
		errors.Is(err, gitprovider.ErrTokenType), errors.Is(err, gitprovider.ErrMissingScopes):
		return httpkit.FailureGitConnectionRejected.Problem()
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return httpkit.FailureGitProviderUnavailable.Problem()
	case errors.Is(err, context.Canceled):
		return httpkit.FailureUnavailable.Problem()
	default:
		if logger != nil {
			logger.Warnw("Git provider operation failed", "provider", kind, "error", err)
		}
		return httpkit.FailureGitProviderUnavailable.Problem()
	}
}
