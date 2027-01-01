package restapi

import "github.com/danielgtaylor/huma/v2"

// Overview of the API document.
const (
	apiDescription = "The Mobius API is the versioned REST and WebSocket interface of a Mobius server. The " +
		"Mobius mobile app and other clients use it to sign in, manage account preferences and LLM " +
		"provider credentials, run coding sessions, queue follow-up tasks, follow system events " +
		"live, and watch host and sandbox resource usage.\n\nEvery Mobius installation hosts its own " +
		"API, so the base URL is the origin of your server, such as `http://192.168.1.10:8080` on " +
		"a trusted network or `https://mobius.example.com` behind a TLS proxy. Paths under " +
		"`/api/v1` are stable within major version 1.\n\nRequests and responses use JSON. Errors use " +
		"RFC 9457 Problem Details with a machine-readable `code`. Authenticated operations take a " +
		"short-lived access token in an `Authorization: Bearer` header."

	problemDescription = "Request error. Codes include invalid_input, invalid_cursor, invalid_credentials, " +
		"forbidden, https_required, origin_forbidden, onboarding_required, already_initialized, " +
		"not_found, method_not_allowed, rate_limited, stream_reset, stream_unavailable, not_ready, " +
		"unavailable, internal_error, profile_required, session_busy, session_not_ready, " +
		"permission_already_resolved, task_queue_full, message_too_large, attachment_too_large, " +
		"unsupported_media_type, unsupported_capability, provider_key_rejected, " +
		"provider_unavailable, provider_connection_in_use, provider_connection_active, " +
		"provider_connection_managed, provider_connection_conflict, git_provider_not_connected, " +
		"git_token_rejected, git_provider_unavailable and metrics_unavailable."
)

var apiTags = []*huma.Tag{
	{
		Name: "System",
		Description: "Liveness, readiness and process status, and the replayable system event journal. These " +
			"operations need no authentication.",
	},
	{
		Name:        "Auth",
		Description: "Installation setup, login, pairing, token rotation, authenticated sessions and password management.",
	},
	{
		Name:        "Account",
		Description: "The signed-in account's profile, preferences and onboarding progress.",
	},
	{
		Name: "Agent Credentials",
		Description: "API keys for the LLM providers that coding sessions run on. Keys are validated with the " +
			"provider before they are saved and are never returned.",
	},
	{
		Name:        "LLM Profiles",
		Description: "Configured LLM model profiles available for starting or switching coding sessions.",
	},
	{
		Name: "Git",
		Description: "Connected Git hosting accounts, and repository search for choosing a project's " +
			"repository. Tokens are connected from the server dashboard.",
	},
	{
		Name: "Projects",
		Description: "Projects pair a Git repository with the setup instructions its coding sessions follow, " +
			"plus configured sandbox images. Each project lists its session count and last activity.",
	},
	{
		Name: "Sessions",
		Description: "First-class coding sessions. Each session owns an isolated Git clone on its own branch, a " +
			"dedicated sandbox container, an authoritative event transcript, a live WebSocket event " +
			"stream, workspace diffs, and pull request workflows.",
	},
	{
		Name: "Tasks",
		Description: "Queued follow-up prompts dispatched across coding sessions within the account's " +
			"concurrency limit.",
	},
	{
		Name: "Monitoring",
		Description: "Host, server and sandbox resource usage, as a current snapshot and as time series sized " +
			"for mobile clients.",
	},
	{
		Name: "Connections",
		Description: "External Git hosting and LLM provider connections, including subscription sign-in " +
			"sessions.",
	},
	{
		Name:        "Harnesses",
		Description: "Coding agent harness version status, updates, rollbacks and automatic update preferences.",
	},
}
