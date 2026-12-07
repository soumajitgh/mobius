package environment_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/client"
	env "github.com/soumajitgh/mobius/server/internal/agent/environment"
	"github.com/soumajitgh/mobius/server/internal/agent/environment/sqlite"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/runner"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/migrations"
)

func registry(t *testing.T) (sqlite.Store, uuid.UUID) {
	t.Helper()
	db, err := database.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Pool.Close() })
	p, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	_, err = db.Pool.Exec("INSERT INTO users(id,name,email,password_hash) VALUES(?,?,?,?)", owner.String(), "Tester", "test@example.org", "unused")
	if err != nil {
		t.Fatal(err)
	}
	return sqlite.Store{DB: db.Pool}, owner
}

func waitVersion(t *testing.T, s sqlite.Store, v env.Version) env.Version {
	t.Helper()
	for {
		cur, err := s.Get(t.Context(), v.Owner, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cur.Terminal() {
			return cur
		}
		select {
		case <-t.Context().Done():
			t.Fatal("build timed out")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func scriptedModel(t *testing.T, owner uuid.UUID) env.Models {
	t.Helper()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools    []json.RawMessage
			Messages []struct {
				Role    string
				Content any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body.Tools) != 4 || r.Header.Get("Authorization") != "Bearer integration-key" {
			t.Errorf("unexpected tools or credential")
		}
		w.Header().Set("Content-Type", "application/json")
		last := body.Messages[len(body.Messages)-1]
		if last.Role == "tool" {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Finished"},"finish_reason":"stop"}]}`)
			return
		}
		command := "printf configured >/opt/environment-test; touch /workspace/transient"
		if strings.Contains(fmt.Sprint(last.Content), "Repair") {
			command = "set -eu; apt-get update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -qy --no-install-recommends openjdk-21-jdk-headless maven postgresql-client >/tmp/setup.log 2>&1 || { tail -30 /tmp/setup.log; exit 1; }; rm -f /tmp/setup.log"
		}
		args, _ := json.Marshal(map[string]any{"command": command, "timeout_seconds": 600})
		fn := map[string]any{"name": "execute_command", "arguments": string(args)}
		msg := map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "setup", "type": "function", "function": fn}}}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg, "finish_reason": "tool_calls"}}})
	}))
	t.Cleanup(provider.Close)
	fs, err := filestore.New(filepath.Join(t.TempDir(), "credentials", "providers.json"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	err = fs.SaveConnection(t.Context(), owner, llm.Connection{Metadata: llm.ConnectionMetadata{ID: "local", Provider: llm.ProviderOpenAICompatible, AuthType: llm.AuthAPIKey}, APIKey: "integration-key", BaseURL: provider.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	service := llm.NewService(fs, nil, nil)
	if err = service.SaveProfile(t.Context(), owner, llm.Profile{ID: "test", Name: "Test", Model: "scripted", ConnectionID: "local"}); err != nil {
		t.Fatal(err)
	}
	return env.EinoModels(service)
}

func TestDockerEnvironment(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_ENVIRONMENT") != "1" {
		t.Skip("run make test-environment")
	}
	ctx := t.Context()
	base, err := env.LoadBase("../../../bin/environment-base")
	if err != nil {
		t.Fatal(err)
	}
	d, err := sandbox.NewEnvironmentDocker(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	s, owner := registry(t)
	models := scriptedModel(t, owner)
	m, err := env.New(ctx, s, d, models, base, env.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cli, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	input := env.Input{Name: "Java", ProfileID: "test", Requirements: []string{"java-21", "maven", "postgresql-client"}}
	v, err := m.Create(ctx, owner, "", input)
	if err != nil {
		t.Fatal(err)
	}
	ready := waitVersion(t, s, v)
	if ready.Status != "ready" {
		events, _ := s.Events(ctx, v.Owner, v.ID, 0)
		t.Fatalf("%s: %s; events %+v", ready.Status, ready.Reason, events)
	}
	defer cli.ImageRemove(context.Background(), ready.Tag(), client.ImageRemoveOptions{})
	if ready.Round != 2 || ready.Repairs != 1 {
		t.Fatalf("unexpected repair count %+v", ready)
	}
	if _, err = m.Launch(ctx, uuid.NewString(), v.ID, uuid.NewString()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-owner launch", err)
	}
	launch := func(project string) string {
		id, err := m.Launch(ctx, v.Owner, v.ID, project)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := uuid.NewString(), uuid.NewString()
	for _, project := range []string{first, second} {
		defer cli.VolumeRemove(context.Background(), "mobius-project-"+v.Owner+"-"+project, client.VolumeRemoveOptions{})
	}
	one := launch(first)
	defer d.Discard(context.Background(), one)
	two := launch(second)
	defer d.Discard(context.Background(), two)
	command := func(id, cmd string) {
		res, e := d.Operation(ctx, id, runner.Operation{Tool: "execute_command", Command: cmd, Seconds: 10})
		if e != nil || res.ExitCode != 0 {
			t.Fatalf("project workspace: %+v %v", res, e)
		}
	}
	command(one, "test -f /opt/environment-test && test ! -e transient && touch one")
	command(two, "test ! -e one && test ! -e transient && test -f /opt/environment-test")
	if err = d.Discard(ctx, one); err != nil {
		t.Fatal(err)
	}
	again := launch(first)
	defer d.Discard(context.Background(), again)
	command(again, "test -e one")

	next, err := m.Create(ctx, owner, v.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	updated := waitVersion(t, s, next)
	if updated.Status != "ready" || updated.Number != 2 || updated.Source != ready.Image || updated.Round != 1 {
		t.Fatalf("modified version: %+v", updated)
	}
	defer cli.ImageRemove(context.Background(), updated.Tag(), client.ImageRemoveOptions{})
	if _, err = m.Launch(ctx, v.Owner, updated.ID, first); !errors.Is(err, env.ErrConflict) {
		t.Fatal("project version pin", err)
	}
}
