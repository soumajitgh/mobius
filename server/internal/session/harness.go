package session

import (
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox/builder"
)

// Harness turns a session's LLM profile into what the sandbox runner needs to
// start one harness. The profile is Mobius's own: the harness never sees it,
// only the model, configuration and key built from it. Each harness the
// runner can start (OpenCode now; Codex or Claude Code later) has one.
type Harness interface {
	// Launch returns the start request for a session running on the profile,
	// without the session ID. An error explains why the profile cannot run.
	Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error)
}

// LaunchOptions are the session settings a harness launch carries besides
// the profile.
type LaunchOptions struct {
	Approval Approval
}

// OpenCode runs sessions as the "mobius" OpenCode agent. Tools outside the
// agent's list are denied, including directories outside the worktree.
type OpenCode struct{}

func (OpenCode) Launch(profile llm.ResolvedProfile, opts LaunchOptions) (protocol.StartRequest, error) {
	a := agent
	if opts.Approval == ApprovalAsk {
		a.Ask = []string{"shell", "edit"}
	}
	config, provider, err := builder.AgentConfig(profile, a)
	if err != nil {
		return protocol.StartRequest{}, err
	}
	return protocol.StartRequest{
		Harness: protocol.HarnessOpenCode, Model: provider + "/" + profile.Profile.Model, Agent: a.Name,
		Config: config, Key: profile.Connection.APIKey,
	}, nil
}

// liveSwitch reports whether a running harness started with from can move to
// to by switching its model, without starting again.
func liveSwitch(from, to protocol.StartRequest) bool {
	return from.Harness == to.Harness && from.Agent == to.Agent && from.Key == to.Key &&
		string(from.Config) == string(to.Config)
}
