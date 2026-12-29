package llm

import "slices"

// antigravityModels are the models the bundled Antigravity CLI offers, by the
// IDs its model option accepts. The CLI refuses any other ID.
var antigravityModels = []string{
	"gemini-4-neon", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-argon",
	"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.1-pro",
}

// AntigravityModels lists the models the Antigravity CLI is known to run.
func AntigravityModels() []string { return slices.Clone(antigravityModels) }
