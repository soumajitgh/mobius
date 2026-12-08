package sandbox_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
)

type fixtureProfile struct{ endpoint string }

func (f fixtureProfile) ResolveProfile(context.Context, uuid.UUID, string) (llm.ResolvedProfile, error) {
	return llm.ResolvedProfile{Profile: llm.Profile{ID: "fixture", Model: "fixture"}, Connection: llm.Connection{BaseURL: f.endpoint, APIKey: "disposable-fixture-key-for-provision-test", Metadata: llm.ConnectionMetadata{Provider: llm.ProviderOpenAICompatible, AuthType: llm.AuthAPIKey}}}, nil
}

func TestProvisionWithOpenCode(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox")
	}
	// The fixture deliberately omits a required command on the first turn.
	// On repair it asks the real OpenCode shell tool to compile the tracked C source.
	var reject atomic.Bool
	var repaired atomic.Bool
	var cancelBuild atomic.Pointer[context.CancelFunc]
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer disposable-fixture-key-for-provision-test" {
			http.Error(w, "missing fixture credential", 401)
			return
		}
		if cancel := cancelBuild.Swap(nil); cancel != nil {
			(*cancel)()
			http.Error(w, "test cancelled", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Stream bool
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		reply := map[string]any{"role": "assistant", "content": `{"status":"prepared","summary":"Fixture tool installed","tools":["mobius-fixture-tool"]}`}
		finish := "stop"
		repair := false
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(string(m.Content), "Resume work on the same image") {
				repair = true
			}
		}
		if repair && !reject.Load() && req.Messages[len(req.Messages)-1].Role != "tool" {
			repaired.Store(true)
			reply = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_fixture", "type": "function", "function": map[string]string{"name": "shell", "arguments": `{"command":"cc /source/helper.c -o /usr/local/bin/mobius-fixture-tool"}`}}}}
			finish = "tool_calls"
		}
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "fixture", "model": "fixture", "choices": []any{map[string]any{"index": 0, "message": reply, "finish_reason": finish}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for i, delta := range []any{reply, map[string]any{}} {
			var reason any
			if i == 1 {
				reason = finish
			}
			msg, _ := json.Marshal(map[string]any{"id": "fixture", "object": "chat.completion.chunk", "model": "fixture", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}})
			fmt.Fprintf(w, "data: %s\n\n", msg)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	model := httptest.NewUnstartedServer(handler)
	host := "host.docker.internal"
	if runtime.GOOS == "linux" {
		bridge, err := net.InterfaceByName("docker0")
		if err != nil {
			t.Skip("local model requires the Docker bridge")
		}
		addresses, err := bridge.Addrs()
		check(t, err)
		host = ""
		for _, a := range addresses {
			ip, _, _ := net.ParseCIDR(a.String())
			if ip.To4() != nil {
				host = ip.String()
				break
			}
		}
		if host == "" {
			t.Skip("Docker bridge has no IPv4 address")
		}
		model.Listener.Close()
		model.Listener, err = net.Listen("tcp", net.JoinHostPort(host, "0"))
		check(t, err)
	}
	model.Start()
	defer model.Close()
	endpoint, _ := url.Parse(model.URL)
	engine, err := docker.New(t.Context())
	check(t, err)
	defer engine.Close()
	dir := t.TempDir()
	db := openDB(t, filepath.Join(dir, "db", "mobius.db"))
	migrate(t, db)
	projects, life, ws := managers(t, db, filepath.Join(dir, "projects"), engine)
	p, err := projects.Create(t.Context(), project.CreateRequest{Name: "OpenCode fixture", RepositoryURL: os.Getenv("MOBIUS_TEST_GIT_URL")})
	check(t, err)
	_, err = ws.PrepareRepository(t.Context(), *p, nil)
	check(t, err)
	repo := ws.RepositoryPath(p.ID)
	check(t, os.WriteFile(filepath.Join(repo, "helper.c"), []byte("#include <stdio.h>\nint main(void){puts(\"fixture 1.0\"); return 0;}\n"), 0600))
	for _, args := range [][]string{{"add", "helper.c"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "Add fixture tool"}} {
		args = append([]string{"-c", "safe.directory=" + repo}, args...)
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		check(t, cmd.Run())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	provision := sandbox.Provisioner{Lifecycle: life, Projects: projects, Profiles: fixtureProfile{"http://" + net.JoinHostPort(host, endpoint.Port()) + "/v1"}}
	s, err := provision.Provision(ctx, sandbox.ProvisionRequest{ProjectID: p.ID, ProfileID: "fixture", Owner: uuid.New()})
	check(t, err)
	defer engine.RemoveImage(context.Background(), s.ImageTag)
	if !repaired.Load() || s.RepairAttempts != 1 || s.RepositoryCommit == "" || s.Status != sandbox.Ready || s.Health != sandbox.Healthy || s.ValidationJSON == "" || s.ContainerID != "" {
		t.Fatalf("unexpected published state: %+v", s)
	}
	_, err = os.Stat(filepath.Join(ws.RepositoryPath(p.ID), ".git"))
	check(t, err)
	reject.Store(true)
	_, err = provision.Provision(ctx, sandbox.ProvisionRequest{ProjectID: p.ID, ProfileID: "fixture", Owner: uuid.New()})
	if err == nil {
		t.Fatal("published a candidate without the required tool")
	}
	previous, err := life.Get(ctx, p.ID)
	check(t, err)
	if previous.ImageID != s.ImageID || previous.Stage != "unhealthy" || previous.RepairAttempts != 1 {
		t.Fatalf("failed rebuild lost previous publication: %+v", previous)
	}
	cancelCtx, stopBuild := context.WithCancel(ctx)
	defer stopBuild()
	cancelBuild.Store(&stopBuild)
	_, err = provision.Provision(cancelCtx, sandbox.ProvisionRequest{ProjectID: p.ID, ProfileID: "fixture", Owner: uuid.New()})
	if err == nil {
		t.Fatal("cancelled build succeeded")
	}
	previous, err = life.Get(ctx, p.ID)
	check(t, err)
	if previous.Stage != "cancelled" || previous.ImageID != s.ImageID {
		t.Fatalf("cancelled rebuild lost image: %+v", previous)
	}
	for _, kind := range []string{"builder", "validator"} {
		left, err := engine.Find(ctx, map[string]string{docker.ManagedLabel: "true", "mobius.project.id": p.ID, "mobius.resource.type": kind})
		check(t, err)
		if len(left) > 0 {
			t.Fatalf("temporary %s survived cancellation", kind)
		}
	}
	// Model an unclean process exit after the stage claim. Recovery may run repeatedly.
	execSQL(t, db, "UPDATE sandboxes SET provision_stage='building',status='provisioning' WHERE project_id=?", p.ID)
	check(t, life.Recover(ctx))
	check(t, life.Recover(ctx))
	previous, err = life.Get(ctx, p.ID)
	check(t, err)
	if previous.Stage != "cancelled" || previous.Status != sandbox.Ready || previous.ImageID != s.ImageID {
		t.Fatalf("unexpected recovered sandbox: %+v", previous)
	}
	check(t, life.EnsureRunning(t.Context(), p.ID))
	defer life.Remove(context.Background(), p.ID)
	waitForRunner(t, t.Context(), life, p.ID)
}
