package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	env "github.com/soumajitgh/mobius/server/internal/agent/environment"
	"github.com/soumajitgh/mobius/server/internal/agent/environment/sqlite"
	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/identity"
	ids "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

func TestEnvironmentReplayOwnership(t *testing.T) {
	ctx := t.Context()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	migrations, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}
	users := identity.New(ids.New(db.DB), make([]byte, 32), zap.NewNop().Sugar())
	const password = "temporary-test-password"
	if err = users.Bootstrap(ctx, identity.BootstrapInput{Email: "admin@example.org", Password: password, Confirmation: password}); err != nil {
		t.Fatal(err)
	}
	if err = users.Create(ctx, identity.CreateAccountInput{AccountInput: identity.AccountInput{Name: "Member", Email: "member@example.org", Password: password}, Role: "user"}); err != nil {
		t.Fatal(err)
	}
	login := func(email string) identity.Pair {
		pair, err := users.Login(ctx, identity.LoginInput{Email: email, Password: password}, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		return pair
	}
	admin, member := login("admin@example.org"), login("member@example.org")
	p, err := users.Authenticate(ctx, admin.Access)
	if err != nil {
		t.Fatal(err)
	}
	store := sqlite.Store{DB: db.Pool}
	v := env.Version{ID: uuid.NewString(), Owner: p.User.ID.String(), EnvironmentID: uuid.NewString(), Status: "pending", Created: time.Now(), Deadline: time.Now().Add(time.Hour)}
	if err = store.Insert(ctx, &v); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	api.Environments(r, &env.Manager{Store: store}, users, func(h http.Handler) http.Handler { return h })
	request := func(method, suffix, token string, status int) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/environments/"+v.ID+suffix, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s status %d: %s", method, suffix, w.Code, w.Body.String())
		}
		return w
	}
	request("GET", "", "", 401)
	request("GET", "/events", member.Access, 404)
	request("POST", "/cancel", member.Access, 404)
	request("POST", "/cancel", admin.Access, 204)
	history := request("GET", "/events", admin.Access, 200)
	var events []env.Event
	if err = json.Unmarshal(history.Body.Bytes(), &events); err != nil || len(events) != 2 {
		t.Fatal(history.Body.String(), err)
	}
	stream := request("GET", "/stream?after=1", admin.Access, 200)
	if !strings.Contains(stream.Body.String(), "event: environment.progress") || !strings.Contains(stream.Body.String(), "cancelled") || strings.Contains(stream.Body.String(), "pending") {
		t.Fatal(stream.Body.String())
	}
}
