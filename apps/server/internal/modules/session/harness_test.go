package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"gorm.io/gorm"
)

func openAIProfile() llm.ResolvedProfile {
	return llm.ResolvedProfile{
		Profile:    llm.Profile{ID: "openai", Name: "GPT", ConnectionID: "conn", Model: "gpt-5.5", Thinking: "high"},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "sk-never-in-config"},
	}
}

func anthropicProfile() llm.ResolvedProfile {
	return llm.ResolvedProfile{
		Profile:    llm.Profile{ID: "anthropic", Name: "Claude", ConnectionID: "conn", Model: "claude-sonnet-5-5", Thinking: "high"},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: "anthropic", AuthType: llm.AuthAPIKey}, APIKey: "sk-ant-never-in-config"},
	}
}

func TestClaudeLaunch(t *testing.T) {
	for _, tc := range []struct {
		approval session.Approval
		wantMode string
	}{
		{session.ApprovalAuto, "bypassPermissions"},
		{session.ApprovalAsk, "default"},
	} {
		t.Run(string(tc.approval), func(t *testing.T) {
			launch, err := session.Claude{}.Launch(anthropicProfile(), session.LaunchOptions{Approval: tc.approval})
			if err != nil {
				t.Fatal(err)
			}
			if launch.Harness != protocol.HarnessClaude || launch.Model != "claude-sonnet-5-5" || launch.Agent != tc.wantMode || launch.Key != "sk-ant-never-in-config" {
				t.Fatalf("launch = %+v", launch)
			}
			if strings.Contains(string(launch.Config), launch.Key) {
				t.Fatal("the key is in the Claude configuration")
			}
			var bundle struct {
				Settings     map[string]any `json:"settings"`
				Instructions string         `json:"instructions"`
			}
			if err := json.Unmarshal(launch.Config, &bundle); err != nil {
				t.Fatal(err)
			}
			perms, _ := bundle.Settings["permissions"].(map[string]any)
			if perms["defaultMode"] != tc.wantMode {
				t.Errorf("defaultMode = %v, want %q", perms["defaultMode"], tc.wantMode)
			}
			if bundle.Settings["effortLevel"] != "high" {
				t.Errorf("effortLevel = %v, want high", bundle.Settings["effortLevel"])
			}
			if !strings.Contains(bundle.Instructions, "Mobius session") {
				t.Errorf("instructions = %q", bundle.Instructions)
			}
		})
	}
}

func TestCodexLaunch(t *testing.T) {
	launch, err := session.Codex{}.Launch(openAIProfile(), session.LaunchOptions{Approval: session.ApprovalAuto})
	if err != nil {
		t.Fatal(err)
	}
	if launch.Harness != protocol.HarnessCodex || launch.Model != "gpt-5.5" || launch.Agent != "agent-full-access" || launch.Key != "sk-never-in-config" {
		t.Fatalf("launch = %+v", launch)
	}
	if strings.Contains(string(launch.Config), launch.Key) {
		t.Fatal("the key is in the Codex configuration")
	}
	var config map[string]any
	if err := json.Unmarshal(launch.Config, &config); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{
		"model": "gpt-5.5", "model_reasoning_effort": "high",
		"approval_policy": "never", "sandbox_mode": "danger-full-access",
	} {
		if config[k] != want {
			t.Errorf("%s = %v, want %v", k, config[k], want)
		}
	}
	if s, _ := config["developer_instructions"].(string); !strings.Contains(s, "Mobius session") {
		t.Errorf("developer_instructions = %q", s)
	}
	policy, _ := config["shell_environment_policy"].(map[string]any)
	excluded, _ := policy["exclude"].([]any)
	if !slices.Contains(excluded, any("CODEX_API_KEY")) {
		t.Errorf("shell environment keeps the key: %v", policy)
	}
}

func TestClaudeSubscriptionLaunch(t *testing.T) {
	launch, err := session.Claude{}.Launch(llm.ResolvedProfile{
		Profile:    llm.Profile{ID: "p", Model: "claude-opus-5-5", ConnectionID: "personal"},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{ID: "personal", Provider: llm.ProviderClaude, AuthType: llm.AuthCLI}},
	}, session.LaunchOptions{Approval: session.ApprovalAuto})
	if err != nil || launch.Login != "personal" || launch.Key != "" {
		t.Fatalf("launch = %+v, %v", launch, err)
	}
}

func TestAntigravityLaunch(t *testing.T) {
	profile := llm.ResolvedProfile{
		Profile:    llm.Profile{ID: "p", Model: "gemini-4-neon", ConnectionID: "google", Thinking: "xhigh"},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{ID: "google", Provider: llm.ProviderAntigravity, AuthType: llm.AuthCLI}},
	}
	for approval, skip := range map[session.Approval]bool{session.ApprovalAuto: true, session.ApprovalAsk: false} {
		launch, err := session.Antigravity{}.Launch(profile, session.LaunchOptions{Approval: approval})
		if err != nil || launch.Login != "google" || launch.Key != "" || launch.Agent != "default" {
			t.Fatalf("launch = %+v, %v", launch, err)
		}
		var config protocol.AntigravityConfig
		if err := json.Unmarshal(launch.Config, &config); err != nil {
			t.Fatal(err)
		}
		if config.SkipPermissions != skip || config.Thinking != "xhigh" || config.Instructions == "" {
			t.Errorf("%s configuration = %+v", approval, config)
		}
	}
}

func TestHarnessSupport(t *testing.T) {
	openai := llm.ConnectionMetadata{Provider: "openai", AuthType: llm.AuthAPIKey}
	anthropic := llm.ConnectionMetadata{Provider: "anthropic", AuthType: llm.AuthAPIKey}
	chatgpt := llm.ConnectionMetadata{Provider: llm.ProviderChatGPT, AuthType: llm.AuthOAuth}
	claude := llm.ConnectionMetadata{Provider: llm.ProviderClaude, AuthType: llm.AuthCLI}
	antigravity := llm.ConnectionMetadata{Provider: llm.ProviderAntigravity, AuthType: llm.AuthCLI}
	gemini := llm.ConnectionMetadata{Provider: "gemini", AuthType: llm.AuthAPIKey}
	temperature := 0.2
	for _, test := range []struct {
		name       string
		connection llm.ConnectionMetadata
		profile    llm.Profile
		want       []string
	}{
		{"openai", openai, llm.Profile{Model: "gpt-5.5"}, []string{session.HarnessOpenCode, session.HarnessCodex}},
		{"anthropic", anthropic, llm.Profile{Model: "claude"}, []string{session.HarnessOpenCode, session.HarnessClaude}},
		{"claude subscription", claude, llm.Profile{Model: "claude"}, []string{session.HarnessClaude}},
		{"antigravity subscription", antigravity, llm.Profile{Model: "gemini-4-neon"}, []string{session.HarnessAntigravity}},
		{"antigravity output limit", antigravity, llm.Profile{Model: "gemini-4-neon", MaxOutputTokens: 100}, nil},
		{"gemini", gemini, llm.Profile{Model: "gemini-3.8-flash"}, []string{session.HarnessOpenCode, session.HarnessAntigravity}},
		{"gemini model Antigravity lacks", gemini, llm.Profile{Model: "gemini-2.5-pro"}, []string{session.HarnessOpenCode}},
		{"gemini temperature", gemini, llm.Profile{Model: "gemini-3.8-flash", Temperature: &temperature}, []string{session.HarnessOpenCode}},
		{"chatgpt", chatgpt, llm.Profile{Model: "gpt-5.5"}, nil},
		{"openai temperature", openai, llm.Profile{Model: "gpt-5.5", Temperature: &temperature}, []string{session.HarnessOpenCode}},
		{"openai output limit", openai, llm.Profile{Model: "gpt-5.5", MaxOutputTokens: 100}, []string{session.HarnessOpenCode}},
		{"anthropic temperature", anthropic, llm.Profile{Model: "claude", Temperature: &temperature}, []string{session.HarnessOpenCode}},
		{"anthropic output limit", anthropic, llm.Profile{Model: "claude", MaxOutputTokens: 100}, []string{session.HarnessOpenCode}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := session.ProfileHarnesses(test.connection, test.profile); !slices.Equal(got, test.want) {
				t.Fatalf("ProfileHarnesses() = %v, want %v", got, test.want)
			}
		})
	}
	if err := (session.Codex{}).Approves(session.ApprovalAsk); err == nil {
		t.Fatal("Codex accepted the ask approval policy")
	}
	if err := (session.Claude{}).Approves(session.ApprovalAsk); err != nil {
		t.Fatalf("Claude rejected ask approval: %v", err)
	}
}

func TestCreateRunsChosenHarness(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, _, projectID := setup(t, runtime)
	owner := testOwnerID
	s, err := m.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: owner, ProfileID: "openai", Harness: session.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if s.HarnessKind != session.HarnessCodex {
		t.Fatalf("harness kind = %q", s.HarnessKind)
	}
	settled(t, m, s.ID)
	if got, err := m.Get(t.Context(), s.ID); err != nil || got.HarnessKind != session.HarnessCodex {
		t.Fatalf("stored session = %+v, %v", got, err)
	}
	runtime.mu.Lock()
	req := runtime.requests[0]
	runtime.mu.Unlock()
	if req.Harness != protocol.HarnessCodex || req.Model != "openai-model" {
		t.Fatalf("start request = %+v", req)
	}

	for _, test := range []struct {
		name string
		req  session.CreateRequest
	}{
		{"unknown harness", session.CreateRequest{ProfileID: "openai", Harness: "unknown"}},
		{"unsupported profile codex", session.CreateRequest{ProfileID: "profile", Harness: session.HarnessCodex}},
		{"unsupported profile claude", session.CreateRequest{ProfileID: "openai", Harness: session.HarnessClaude}},
		{"ask approval", session.CreateRequest{ProfileID: "openai", Harness: session.HarnessCodex, Approval: session.ApprovalAsk}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.req.ProjectID, test.req.OwnerID = projectID, owner
			if _, err := m.Create(t.Context(), test.req); !errors.Is(err, session.ErrInvalid) {
				t.Fatalf("Create() = %v, want ErrInvalid", err)
			}
		})
	}

	// A Codex session cannot switch to a profile or a policy Codex cannot run.
	if err := m.SetProfile(t.Context(), s.ID, "profile"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("SetProfile(anthropic) = %v, want ErrInvalid", err)
	}
	if err := m.SetApproval(t.Context(), s.ID, session.ApprovalAsk); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("SetApproval(ask) = %v, want ErrInvalid", err)
	}
	if err := m.SetProfile(t.Context(), s.ID, "openai-mini"); err != nil {
		t.Fatalf("SetProfile(openai) = %v", err)
	}

	// Claude Code runs Anthropic profiles and supports both auto and ask approvals.
	cs, err := m.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: owner, ProfileID: "profile", Harness: session.HarnessClaude, Approval: session.ApprovalAsk})
	if err != nil {
		t.Fatalf("Create(claude) = %v", err)
	}
	if cs.HarnessKind != session.HarnessClaude {
		t.Fatalf("claude harness kind = %q", cs.HarnessKind)
	}
	settled(t, m, cs.ID)
	if err := m.SetProfile(t.Context(), cs.ID, "openai"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("SetProfile(openai) on claude = %v, want ErrInvalid", err)
	}
	if err := m.SetApproval(t.Context(), cs.ID, session.ApprovalAuto); err != nil {
		t.Fatalf("SetApproval(auto) on claude = %v", err)
	}
}

func TestDefaultHarness(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, db, projectID := setup(t, runtime)
	owner := addUser(t, db)
	if kind, err := m.DefaultHarness(t.Context(), owner); err != nil || kind != session.HarnessOpenCode {
		t.Fatalf("DefaultHarness() = %q, %v, want opencode", kind, err)
	}
	if err := m.SetDefaultHarness(t.Context(), owner, "unknown"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("SetDefaultHarness(unknown) = %v, want ErrInvalid", err)
	}
	for _, kind := range []string{session.HarnessCodex, session.HarnessClaude, session.HarnessOpenCode, session.HarnessCodex} {
		if err := m.SetDefaultHarness(t.Context(), owner, kind); err != nil {
			t.Fatal(err)
		}
	}
	if kind, err := m.DefaultHarness(t.Context(), owner); err != nil || kind != session.HarnessCodex {
		t.Fatalf("DefaultHarness() = %q, %v, want codex", kind, err)
	}
	s, err := m.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: owner, ProfileID: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	if s.HarnessKind != session.HarnessCodex {
		t.Fatalf("new session harness = %q, want the default", s.HarnessKind)
	}
	// Changing the default leaves existing sessions on their harness.
	if err := m.SetDefaultHarness(t.Context(), owner, session.HarnessOpenCode); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Get(t.Context(), s.ID); err != nil || got.HarnessKind != session.HarnessCodex {
		t.Fatalf("existing session = %+v, %v", got, err)
	}
}

func addUser(t *testing.T, db *gorm.DB) uuid.UUID {
	t.Helper()
	var existing string
	if err := db.Table("users").Select("id").Where("deleted_at IS NULL").Take(&existing).Error; err == nil {
		id, parseErr := uuid.Parse(existing)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		return id
	}
	id := uuid.New()
	if err := db.WithContext(context.Background()).Table("users").Create(map[string]any{
		"id":            id.String(),
		"name":          "Test",
		"email":         id.String() + "@example.com",
		"password_hash": "x",
	}).Error; err != nil {
		t.Fatal(err)
	}
	return id
}
