package session_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/session"
)

func openAIProfile() llm.ResolvedProfile {
	return llm.ResolvedProfile{
		Profile:    llm.Profile{ID: "openai", Name: "GPT", ConnectionID: "conn", Model: "gpt-5.5", Thinking: "high"},
		Connection: llm.Connection{Metadata: llm.ConnectionMetadata{Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "sk-never-in-config"},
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

func TestHarnessSupport(t *testing.T) {
	openai := llm.ConnectionMetadata{Provider: "openai", AuthType: llm.AuthAPIKey}
	anthropic := llm.ConnectionMetadata{Provider: "anthropic", AuthType: llm.AuthAPIKey}
	chatgpt := llm.ConnectionMetadata{Provider: llm.ProviderChatGPT, AuthType: llm.AuthOAuth}
	temperature := 0.2
	for _, test := range []struct {
		name       string
		connection llm.ConnectionMetadata
		profile    llm.Profile
		want       []string
	}{
		{"openai", openai, llm.Profile{Model: "gpt-5.5"}, []string{session.HarnessOpenCode, session.HarnessCodex}},
		{"anthropic", anthropic, llm.Profile{Model: "claude"}, []string{session.HarnessOpenCode}},
		{"chatgpt", chatgpt, llm.Profile{Model: "gpt-5.5"}, nil},
		{"temperature", openai, llm.Profile{Model: "gpt-5.5", Temperature: &temperature}, []string{session.HarnessOpenCode}},
		{"output limit", openai, llm.Profile{Model: "gpt-5.5", MaxOutputTokens: 100}, []string{session.HarnessOpenCode}},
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
}

func TestCreateRunsChosenHarness(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, _, projectID := setup(t, runtime)
	owner := uuid.New()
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
		{"unknown harness", session.CreateRequest{ProfileID: "openai", Harness: "claude"}},
		{"unsupported profile", session.CreateRequest{ProfileID: "profile", Harness: session.HarnessCodex}},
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
}

func TestDefaultHarness(t *testing.T) {
	runtime := &fakeRuntime{script: ready}
	m, db, projectID := setup(t, runtime)
	owner := addUser(t, db)
	if kind, err := m.DefaultHarness(t.Context(), owner); err != nil || kind != session.HarnessOpenCode {
		t.Fatalf("DefaultHarness() = %q, %v, want opencode", kind, err)
	}
	if err := m.SetDefaultHarness(t.Context(), owner, "claude"); !errors.Is(err, session.ErrInvalid) {
		t.Fatalf("SetDefaultHarness(claude) = %v, want ErrInvalid", err)
	}
	for _, kind := range []string{session.HarnessCodex, session.HarnessOpenCode, session.HarnessCodex} {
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

func addUser(t *testing.T, db *sql.DB) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := db.ExecContext(context.Background(), "INSERT INTO users (id, name, email, password_hash) VALUES (?, 'Test', ?, 'x')", id.String(), id.String()+"@example.com"); err != nil {
		t.Fatal(err)
	}
	return id
}
