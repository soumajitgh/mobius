package protocol

// AntigravityStateDir is where the Antigravity CLI keeps its sign-in, settings
// and conversations, relative to HOME.
const AntigravityStateDir = ".gemini/antigravity-cli"

// AntigravityLoginFiles names the files that hold the CLI's Google sign-in. The
// first has the account's tokens and always exists after a sign-in.
func AntigravityLoginFiles() []string {
	return []string{"antigravity-oauth-token-unified", "antigravity-oauth-token-unified-session"}
}

// AntigravityConfig is a StartRequest's Config for the Antigravity harness.
type AntigravityConfig struct {
	// Instructions are appended to the CLI's own system prompt.
	Instructions string `json:"instructions,omitempty"`
	// Thinking is a thinking level, or empty for the model's default.
	Thinking string `json:"thinking,omitempty"`
	// SkipPermissions lets the CLI act without asking.
	SkipPermissions bool `json:"skip_permissions,omitempty"`
}

// AntigravityEnv returns the environment every run of the CLI needs in a
// container: it has no keyring, so the sign-in must stay in files, and Mobius
// installs new versions itself.
func AntigravityEnv() []string {
	return []string{
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1",
		"AGY_ACP_FORCE_FILE_STORAGE=1",
		// The interactive CLI ignores "1".
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
	}
}
