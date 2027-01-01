package sessionapi

import (
	"net/http"
	"reflect"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

// Routes mounts all authenticated Sessions and Tasks REST routes onto
// the caller's pre-authenticated fast and slow read/write router groups.
func Routes(reads, writes, slowReads, slowWrites rest.Group, deps SessionDependencies) {
	if deps.Sessions == nil {
		return
	}
	h := newSessionHandlers(deps)

	// Fast reads (10s timeout + ReadLimit)
	rest.Register(reads, rest.Operation{
		ID: "listSessions", Method: http.MethodGet, Path: sessionsPath, Tag: "Sessions",
		Summary: "List sessions",
		Description: "Lists the signed-in user's sessions across active projects, or within a single project when " +
			"project_id is provided. Results are paginated by cursor.",
		Returns: "A page of sessions.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.list)
	rest.Register(reads, rest.Operation{
		ID: "getSession", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}", Tag: "Sessions",
		Summary:     "Get session",
		Description: "Returns a single session owned by the signed-in user.",
		Returns:     "The session.",
		Errors:      []int{http.StatusNotFound},
	}, h.get)
	rest.Register(reads, rest.Operation{
		ID: "listSessionEvents", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/events", Tag: "Sessions",
		Summary: "List session transcript events",
		Description: "Returns persisted transcript events in ascending sequence order after an exclusive cursor. " +
			"Follow live events, streaming text deltas, and status updates on the WebSocket at " +
			"/api/v1/sessions/{sessionId}/stream.",
		Returns: "Transcript event page.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.listEvents)
	rest.Register(reads, rest.Operation{
		ID: "listSessionCommands", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/commands", Tag: "Sessions",
		Summary:     "List session slash commands",
		Description: "Returns the latest slash commands advertised by the session's ACP harness.",
		Returns:     "Available ACP slash commands for the session.",
		Errors:      []int{http.StatusNotFound},
	}, h.listCommands)
	rest.Register(reads, rest.Operation{
		ID: "getSessionAttachment", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/attachments/{attachmentId}", Tag: "Sessions",
		Summary:     "Download session image attachment",
		Description: "Streams a previously uploaded image attachment for the session.",
		Returns:     "Image binary content.",
		Errors:      []int{http.StatusNotFound},
		Content:     imageContent,
	}, h.getAttachment)
	rest.Register(reads, rest.Operation{
		ID: "getSessionMetrics", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/metrics", Tag: "Sessions",
		Summary: "Get session sandbox metrics",
		Description: "Returns recent CPU and memory usage for the session's sandbox container as aligned time-series " +
			"columns. Pass after (Unix ms) to fetch points incrementally.",
		Returns: "Session sandbox metrics.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.metrics)

	// Fast writes (10s timeout + WriteLimit)
	rest.Register(writes, rest.Operation{
		ID: "createSession", Method: http.MethodPost, Path: sessionsPath, Tag: "Sessions",
		Summary: "Create a session",
		Description: "Creates and starts a new coding session in the requested project. The session runs harness when " +
			"given, otherwise the account's default harness, and keeps it for its lifetime. Uses profile_id " +
			"when given, otherwise the account's default or first LLM profile the harness can run. Fails with " +
			"400 invalid_input when the harness cannot run the profile or the approval policy.",
		Status:  http.StatusCreated,
		Returns: "The newly created session.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.create)
	rest.Register(writes, rest.Operation{
		ID: "updateSession", Method: http.MethodPatch, Path: sessionsPath + "/{sessionId}", Tag: "Sessions",
		Summary: "Update session",
		Description: "Partially updates a session's title, starred state, LLM profile, or approval policy. Changing " +
			"profile_id or approval while a turn is running fails with 409 session_busy. The harness cannot " +
			"change; a profile or policy it cannot run fails with 400 invalid_input.",
		Returns: "The updated session.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.update)
	rest.Register(writes, rest.Operation{
		ID: "deleteSession", Method: http.MethodDelete, Path: sessionsPath + "/{sessionId}", Tag: "Sessions",
		Summary:     "Delete session",
		Description: "Stops any running turn and removes the session, its sandbox and workspace.",
		Status:      http.StatusNoContent,
		Returns:     "Session deleted.",
		Errors:      []int{http.StatusNotFound},
	}, h.delete)
	rest.Register(writes, rest.Operation{
		ID: "startSession", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/start", Tag: "Sessions",
		Summary: "Start or restart session",
		Description: "Starts the session's sandbox and harness. Fails with 409 session_busy when a start or turn is " +
			"already in progress.",
		Status:  http.StatusAccepted,
		Returns: "Session start initiated.",
		Errors:  []int{http.StatusNotFound, http.StatusConflict},
	}, h.start)
	rest.Register(writes, rest.Operation{
		ID: "sendSessionMessage", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/messages", Tag: "Sessions",
		Summary: "Send message to session",
		Description: "Records the user's message (with optional workspace file/folder references and uploaded image " +
			"attachments) and starts an agent turn. Fails with 409 profile_required after the selected model " +
			"is removed, 409 session_busy while a turn is running, 422 unsupported_capability when images are " +
			"attached for a harness that does not advertise image input, or 503 session_not_ready while the " +
			"session is not ready.",
		Status:    http.StatusAccepted,
		Returns:   "Message accepted and turn started.",
		Errors:    []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity, http.StatusServiceUnavailable},
		BodyLimit: 64 << 10,
	}, h.sendMessage)
	rest.Register(writes, rest.Operation{
		ID: "cancelSessionTurn", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/cancel", Tag: "Sessions",
		Summary:     "Cancel running turn",
		Description: "Requests cancellation of the currently running turn, if any.",
		Status:      http.StatusNoContent,
		Returns:     "Cancellation requested.",
		Errors:      []int{http.StatusNotFound},
	}, h.cancelTurn)
	rest.Register(writes, rest.Operation{
		ID: "replySessionPermission", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/permissions/{itemId}", Tag: "Sessions",
		Summary: "Answer permission request",
		Description: "Answers a pending tool permission request in the running turn. Fails with 409 " +
			"permission_already_resolved when the request is no longer waiting.",
		Status:  http.StatusAccepted,
		Returns: "Permission answer delivered.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.replyPermission)
	rest.Register(writes, rest.Operation{
		ID: "submitSessionPullRequest", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/pull-request", Tag: "Sessions",
		Summary:     "Create or update pull request",
		Description: "Dispatches an agent turn to commit, push, and create or update the session's pull request.",
		Status:      http.StatusAccepted,
		Returns:     "Pull request workflow started.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable},
		BodyLimit:   32 << 10,
	}, h.submitPR)
	rest.Register(writes, rest.Operation{
		ID: "pushSessionBranch", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/push", Tag: "Sessions",
		Summary:     "Commit and push session branch",
		Description: "Dispatches an agent turn to commit uncommitted changes and push the session's branch.",
		Status:      http.StatusAccepted,
		Returns:     "Push workflow started.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable},
	}, h.pushBranch)

	// Slow reads (30s timeout + ReadLimit)
	rest.Register(slowReads, rest.Operation{
		ID: "getSessionChanges", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/changes", Tag: "Sessions",
		Summary: "Get session workspace changes",
		Description: "Reads the Git diff of the session's workspace (committed and uncommitted) against its base " +
			"branch. Pass include_hunks=false for a lightweight file summary, or path to inspect a single " +
			"file's hunks. Summary totals (file_count, additions, deletions) match the returned files.",
		Returns: "Workspace changes.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusServiceUnavailable},
	}, h.changes)
	rest.Register(slowReads, rest.Operation{
		ID: "listSessionFiles", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/files", Tag: "Sessions",
		Summary: "List session workspace files",
		Description: "Lists tracked and non-ignored untracked files inside the session's sandbox workspace with Git " +
			"status and recent-edit metadata for file pickers and context suggestions.",
		Returns: "Bounded listing of session workspace files.",
		Errors:  []int{http.StatusNotFound, http.StatusServiceUnavailable},
	}, h.listFiles)
	rest.Register(slowReads, rest.Operation{
		ID: "getSessionPullRequest", Method: http.MethodGet, Path: sessionsPath + "/{sessionId}/pull-request", Tag: "Sessions",
		Summary: "Get session pull request state and commit history",
		Description: "Returns the session's branch, associated pull request (if any), Git provider connection status, " +
			"uncommitted state, and branch commit log.",
		Returns: "Pull request state and Git history.",
		Errors:  []int{http.StatusNotFound},
	}, h.getPR)

	// Slow writes (30s timeout + WriteLimit)
	rest.Register(slowWrites, rest.Operation{
		ID: "uploadSessionAttachment", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/attachments", Tag: "Sessions",
		Summary: "Upload session image attachment",
		Description: "Uploads a PNG, JPEG, WebP or GIF image (up to 8 MiB) into the session's state directory so it " +
			"can be attached to a subsequent prompt via attachment_ids.",
		Status:  http.StatusCreated,
		Returns: "Image attachment stored.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusServiceUnavailable},
		Upload:  attachmentUpload,
		Before:  limitAttachment,
	}, h.uploadAttachment)
	rest.Register(slowWrites, rest.Operation{
		ID: "draftSessionPullRequest", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/pull-request/draft", Tag: "Sessions",
		Summary: "Generate pull request draft",
		Description: "Inspects the session's diff and commit history to generate a suggested pull request title, body, " +
			"and commit message.",
		Returns: "Generated pull request draft.",
		Errors:  []int{http.StatusNotFound, http.StatusServiceUnavailable},
	}, h.draftPR)
	rest.Register(slowWrites, rest.Operation{
		ID: "syncSessionPullRequest", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/pull-request/sync", Tag: "Sessions",
		Summary:     "Sync pull request state",
		Description: "Queries the Git provider for the latest pull request state on the session's branch.",
		Returns:     "Synced pull request metadata (or null if none exists).",
		Errors:      []int{http.StatusNotFound, http.StatusServiceUnavailable},
	}, h.syncPR)
	rest.Register(slowWrites, rest.Operation{
		ID: "openSessionEditor", Method: http.MethodPost, Path: sessionsPath + "/{sessionId}/editor", Tag: "Sessions",
		Summary: "Launch session web editor",
		Description: "Starts OpenVSCode Server inside the session's running sandbox and returns the URL to open its " +
			"workspace.",
		Returns: "Web editor launch URL.",
		Errors:  []int{http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable},
	}, h.openEditor)

	// Tasks (10s timeout + ReadLimit/WriteLimit)
	h.taskRoutes(reads, writes)
}

// StreamRoutes mounts the long-lived WebSocket session and browser
// streams outside HTTP timeout and compression middleware.
func StreamRoutes(r chi.Router, deps SessionDependencies) {
	if deps.Sessions == nil {
		return
	}
	h := newSessionHandlers(deps)
	r.Get(sessionsPath+"/{sessionId}/stream", h.stream)
	r.Get(sessionsPath+"/{sessionId}/browser/stream", h.browserStream)
}

// DescribeStreams documents the session WebSockets in spec.
func DescribeStreams(spec *rest.Spec) {
	spec.Stream(sessionsPath+"/{sessionId}/stream", []reflect.Type{reflect.TypeFor[SessionStreamFrame]()}, nil)
	spec.Stream(sessionsPath+"/{sessionId}/browser/stream",
		[]reflect.Type{reflect.TypeFor[BrowserStreamFrame]()}, []reflect.Type{reflect.TypeFor[BrowserStreamMessage]()})
}
