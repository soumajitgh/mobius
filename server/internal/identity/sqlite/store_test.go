package sqlite_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/httpserver"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/internal/web"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

func TestIdentityLifecycle(t *testing.T) {
	c := context.Background()
	db, e := database.OpenSQLite(c, filepath.Join(t.TempDir(), "identity.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Pool.Close()
	provider, e := migrations.Provider(db.Pool, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = provider.Up(c); e != nil {
		t.Fatal(e)
	}
	repo := identitysqlite.New(db.DB)
	s := identity.New(repo, make([]byte, 32), zap.NewNop().Sugar())
	journal := event.New(100)
	router := httpserver.Router(t.Context(), system.New(journal, time.Now), journal, httpserver.NewStream(journal, api.WriteProblem), s, nil, nil, web.Projects{}, nil, config.Config{}, zap.NewNop().Sugar())
	request := func(method, path, body, token string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://example.org"+path, strings.NewReader(body))
		if strings.HasPrefix(path, "/web") {
			r.Header.Set("Origin", "http://example.org")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			r.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	for _, asset := range []string{"app.css", "htmx.min.js", "form.js", "favicon.svg"} {
		w := request("GET", "/web/assets/"+asset, "", "", nil)
		if w.Code != http.StatusOK || w.Body.Len() == 0 || w.Header().Get("ETag") == "" {
			t.Errorf("embedded dashboard asset %s returned status %d", asset, w.Code)
		}
	}
	if w := request("GET", "/web/", "", "", nil); w.Header().Get("Location") != "/web/onboarding" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/api/v1/auth/signin", "{}", "", nil); w.Code != 409 {
		t.Fatal(w.Code)
	}
	page := request("GET", "/web/onboarding", "", "", nil)
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), "setup_credential") || !strings.Contains(page.Body.String(), `name="name"`) {
		t.Fatal("unexpected onboarding fields")
	}
	i := identity.BootstrapInput{Name: " Ada Lovelace ", Email: " ada@Example.com ", Password: " an adequate 🔐 password ", Confirmation: " an adequate 🔐 password "}
	if w := request("POST", "/api/v1/onboarding", `{"email":"ada@example.com","password":"an adequate password","password_confirmation":"an adequate password"}`, "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("missing name got status %d", w.Code)
	}
	if w := request("POST", "/api/v1/onboarding", `{"name":"Ada Lovelace","email":"ada@example.com","password":"an adequate password","password_confirmation":"mismatch"}`, "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("mismatched confirmation got status %d", w.Code)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- s.Bootstrap(c, i) }()
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, identity.ErrConflict) || b == nil && errors.Is(a, identity.ErrConflict)) {
		t.Fatal(a, b)
	}
	if ok, e := s.Initialized(c); !ok || e != nil {
		t.Fatal(ok, e)
	}
	if w := request("GET", "/web/onboarding", "", "", nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	form := url.Values{"email": {i.Email}, "password": {i.Password}}.Encode()
	browser := request("POST", "/web/signin", form, "", nil)
	if browser.Code != 303 || browser.Header().Get("Location") != "/web/" {
		t.Fatal(browser.Code, browser.Body.String())
	}
	cookies := browser.Result().Cookies()
	if w := request("GET", "/web/", "", "", cookies); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, cookie := range cookies {
		if cookie.Name == "mobius_refresh" {
			browser = request("GET", "/web/", "", "", []*http.Cookie{cookie})
			if browser.Code != 200 || len(browser.Result().Cookies()) != 2 {
				t.Fatal("browser refresh", browser.Code)
			}
			cookies = browser.Result().Cookies()
			break
		}
	}
	for range 2 {
		if w := request("POST", "/web/logout", "", "", cookies); w.Code != 303 {
			t.Fatal(w.Code)
		}
	}
	if w := request("GET", "/web/", "", "", cookies); w.Header().Get("Location") != "/web/signin" {
		t.Fatal(w.Code)
	}
	for _, body := range []string{`{"role":"admin"}`, `{broken`, `{} {}`} {
		if w := request("POST", "/api/v1/auth/signin", body, "", nil); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	login := identity.LoginInput{Email: i.Email, Password: i.Password}
	loginBody, e := json.Marshal(map[string]string{"email": login.Email, "password": login.Password})
	if e != nil {
		t.Fatal(e)
	}
	signIn := request("POST", "/api/v1/auth/signin", string(loginBody), "", nil)
	var tokens api.TokenPair
	if signIn.Code != http.StatusOK || json.Unmarshal(signIn.Body.Bytes(), &tokens) != nil || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatalf("API sign-in returned status %d or an invalid token pair", signIn.Code)
	}
	pair := identity.Pair{Access: tokens.AccessToken, Refresh: tokens.RefreshToken}
	p, e := s.Authenticate(c, pair.Access)
	if e != nil {
		t.Fatal(e)
	}
	fresh, e := s.Refresh(c, pair.Refresh)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Refresh(c, pair.Refresh); !errors.Is(e, identity.ErrDenied) {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(c, fresh.Access); !errors.Is(e, identity.ErrDenied) {
		t.Fatal(e)
	}
	wrong := login
	wrong.Password = "incorrect example password"
	if _, err := s.Login(c, wrong, "", "", false); !errors.Is(err, identity.ErrDenied) {
		t.Fatal(err)
	}
	pair, e = s.Login(c, login, "", "", false)
	if e != nil {
		t.Fatal(e)
	}
	p, e = s.Authenticate(c, pair.Access)
	if e != nil {
		t.Fatal(e)
	}
	if w := request("POST", "/api/v1/users", "{}", pair.Access, nil); w.Code != 404 {
		t.Fatal(w.Code)
	}

	if w := request("GET", "/api/v1/auth/me", "", pair.Access, nil); w.Code != 200 || strings.Contains(w.Body.String(), "password") || !strings.Contains(w.Body.String(), `"name":"Ada Lovelace"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if name, email := repo.GitIdentity(c, p.User.ID); name != "Ada Lovelace" || email != "ada@example.com" {
		t.Fatalf("default repo.GitIdentity = (%q, %q)", name, email)
	}
	if w := request("PATCH", "/api/v1/auth/me", `{"git_author_name":"Ada Bot","git_author_email":"ada@users.noreply.github.com"}`, pair.Access, nil); w.Code != 204 {
		t.Fatalf("update git author identity got %d: %s", w.Code, w.Body.String())
	}
	if name, email := repo.GitIdentity(c, p.User.ID); name != "Ada Bot" || email != "ada@users.noreply.github.com" {
		t.Fatalf("override repo.GitIdentity = (%q, %q)", name, email)
	}
	if w := request("GET", "/api/v1/auth/me", "", pair.Access, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"git_author_name":"Ada Bot"`) || !strings.Contains(w.Body.String(), `"git_author_email":"ada@users.noreply.github.com"`) {
		t.Fatalf("GET /me missing git author overrides: %d %s", w.Code, w.Body.String())
	}
	if w := request("PATCH", "/api/v1/auth/me", `{"git_author_name":"","git_author_email":""}`, pair.Access, nil); w.Code != 204 {
		t.Fatalf("clear git author identity got %d: %s", w.Code, w.Body.String())
	}
	if name, email := repo.GitIdentity(c, p.User.ID); name != "Ada Lovelace" || email != "ada@example.com" {
		t.Fatalf("cleared repo.GitIdentity = (%q, %q)", name, email)
	}
	if w := request("POST", "/api/v1/auth/logout", "", "", []*http.Cookie{{Name: "mobius_access", Value: pair.Access}}); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if e = s.Logout(c, p); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Refresh(c, pair.Refresh); !errors.Is(e, identity.ErrDenied) {
		t.Fatal(e)
	}
	expiring, e := s.Login(c, login, "", "", false)
	if e != nil {
		t.Fatal(e)
	}
	expiringPrincipal, e := s.Authenticate(c, expiring.Access)
	if e != nil {
		t.Fatal(e)
	}
	member, e := repo.ByEmail(c, strings.ToLower(strings.TrimSpace(login.Email)))
	if e != nil || member.LastLoginAt == nil {
		t.Fatalf("read last login time: %v", e)
	}
	var expiresAt time.Time
	var ipAddress *string
	e = db.Pool.QueryRowContext(c, "SELECT expires_at, ip_address FROM sessions WHERE id=?", expiringPrincipal.Session).Scan(&expiresAt, &ipAddress)
	if e != nil || !expiresAt.Equal(member.LastLoginAt.AddDate(0, 0, 30)) || ipAddress != nil {
		t.Fatalf("read session expiry and nullable IP: %v", e)
	}
	if _, e = db.Pool.ExecContext(c, "UPDATE sessions SET expires_at=? WHERE id=?",
		time.Now().UTC().Add(-time.Hour).Format(database.SQLiteTimestamp), expiringPrincipal.Session); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(c, expiring.Access); !errors.Is(e, identity.ErrDenied) {
		t.Fatalf("expired session authentication: %v", e)
	}
	if _, e = s.Refresh(c, expiring.Refresh); !errors.Is(e, identity.ErrDenied) {
		t.Fatalf("expired session refresh: %v", e)
	}
	if w := request("PATCH", "/api/v1/auth/me", `{"password":"new instance password"}`, pair.Access, nil); w.Code != 401 {
		t.Fatal(w.Code)
	}
	updated, err := s.Login(c, login, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if w := request("PATCH", "/api/v1/auth/me", `{"password":"new instance password"}`, updated.Access, nil); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if _, err = s.Authenticate(c, updated.Access); !errors.Is(err, identity.ErrDenied) {
		t.Fatal(err)
	}

}

func TestSyncRootRestoresDeletedAndDemotedAdmin(t *testing.T) {
	c := context.Background()
	db, e := database.OpenSQLite(c, filepath.Join(t.TempDir(), "identity-sync.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Pool.Close()
	provider, e := migrations.Provider(db.Pool, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = provider.Up(c); e != nil {
		t.Fatal(e)
	}
	repo := identitysqlite.New(db.DB)
	s := identity.New(repo, make([]byte, 32), zap.NewNop().Sugar())

	input := identity.BootstrapInput{Email: " Root@Example.org ", Password: "initial password", Confirmation: "initial password"}
	action, e := s.SyncRootUser(c, input)
	if e != nil || action != identity.SyncCreated {
		t.Fatalf("initial SyncRootUser = (%v, %v), want SyncCreated", action, e)
	}
	action, e = s.SyncRootUser(c, input)
	if e != nil || action != identity.SyncUnchanged {
		t.Fatalf("repeat SyncRootUser = (%v, %v), want SyncUnchanged", action, e)
	}

	u, e := repo.ByEmail(c, "root@example.org")
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Format(database.SQLiteTimestamp)
	if e := db.DB.WithContext(c).Exec("UPDATE users SET role='user', is_active=0, deleted_at=? WHERE id=?", now, u.ID).Error; e != nil {
		t.Fatal(e)
	}
	if _, e := s.Login(c, identity.LoginInput{Email: "root@example.org", Password: "initial password"}, "", "", true); !errors.Is(e, identity.ErrDenied) {
		t.Fatalf("expected deleted/demoted root login to fail, got %v", e)
	}

	updated := identity.BootstrapInput{Email: "root@example.org", Password: "restored password", Confirmation: "restored password"}
	action, e = s.SyncRootUser(c, updated)
	if e != nil || action != identity.SyncUpdated {
		t.Fatalf("restore SyncRootUser = (%v, %v), want SyncUpdated", action, e)
	}
	if _, e := s.Login(c, identity.LoginInput{Email: "root@example.org", Password: "restored password"}, "", "", true); e != nil {
		t.Fatalf("expected restored admin login to succeed, got %v", e)
	}
}

func TestMigrateToSingleAccount(t *testing.T) {
	ctx := t.Context()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	migration, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migration.UpTo(ctx, 20261207000000); err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	secondary := uuid.New()
	session := uuid.New()
	_, err = db.Pool.ExecContext(ctx, `
		INSERT INTO users (id,name,email,password_hash,role,created_at) VALUES
		  (?,'Owner','owner@example.org','unused','admin','2026-12-01'),
		  (?,'Secondary','secondary@example.org','unused','admin','2026-12-02');
	`, owner, secondary)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Pool.ExecContext(ctx, `
		INSERT INTO sessions(id,user_id,token_family_id,refresh_token_hash,user_agent,expires_at)
		VALUES(?,?,'family','hash','','2099-01-01')
	`, session, secondary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = migration.Up(ctx); err != nil {
		t.Fatal(err)
	}
	repo := identitysqlite.New(db.DB)
	got, err := repo.Owner(ctx)
	if err != nil || got.ID != owner {
		t.Fatalf("selected owner %v: %v", got.ID, err)
	}
	if _, err = repo.ByEmail(ctx, "secondary@example.org"); !errors.Is(err, identity.ErrMissing) {
		t.Fatalf("archived account lookup: %v", err)
	}
	if _, err = repo.Current(ctx, session); !errors.Is(err, identity.ErrDenied) {
		t.Fatalf("archived session authentication: %v", err)
	}
	var archived, revoked bool
	err = db.Pool.QueryRowContext(ctx, `
		SELECT (SELECT NOT is_active AND deleted_at IS NOT NULL FROM users WHERE id=?),
		       (SELECT revoked_at IS NOT NULL FROM sessions WHERE id=?)
	`, secondary, session).Scan(&archived, &revoked)
	if err != nil || !archived || !revoked {
		t.Fatalf("archive or revocation missing: %v", err)
	}
	_, err = db.Pool.ExecContext(ctx, "INSERT INTO users(id,name,email,password_hash) VALUES(?,'Extra','extra@example.org','unused')", uuid.New())
	if err == nil {
		t.Fatal("SQLite accepted a second live account")
	}
}

func TestUserSettingsMigrationConsolidatesSettings(t *testing.T) {
	ctx := t.Context()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "user-settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	migration, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Apply up through 20261219010000 (when session_preferences and users.git_author_* still exist).
	if _, err := migration.UpTo(ctx, 20261219010000); err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	now := time.Now().UTC().Format(database.SQLiteTimestamp)
	if _, err := db.Pool.ExecContext(ctx, `
		INSERT INTO users(id,name,email,password_hash,role,git_author_name,git_author_email)
		VALUES(?,'Ada Lovelace','ada@example.org','unused','admin','Ada Commits','ada@users.noreply.github.com')
	`, owner.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.ExecContext(ctx, `
		UPDATE instance_state SET initialized=1, initialized_at=?, owner_id=?, updated_at=? WHERE id=1
	`, now, owner.String(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.ExecContext(ctx, `
		INSERT INTO session_preferences(owner_id,default_harness,updated_at) VALUES(?,'codex',?)
	`, owner.String(), now); err != nil {
		t.Fatal(err)
	}

	// Apply the consolidation migration (20261220000000_user_settings.sql).
	if _, err := migration.Up(ctx); err != nil {
		t.Fatal(err)
	}

	var harness, gitProvider, gitName, gitEmail string
	if err := db.Pool.QueryRowContext(ctx, `
		SELECT default_harness, default_git_provider, git_author_name, git_author_email
		FROM user_settings WHERE owner_id=?
	`, owner.String()).Scan(&harness, &gitProvider, &gitName, &gitEmail); err != nil {
		t.Fatalf("read migrated user_settings: %v", err)
	}
	if harness != "codex" || gitProvider != "" || gitName != "Ada Commits" || gitEmail != "ada@users.noreply.github.com" {
		t.Fatalf("migrated user_settings = (%q, %q, %q, %q)", harness, gitProvider, gitName, gitEmail)
	}
	var legacyTables int
	if err := db.Pool.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name='session_preferences'`).Scan(&legacyTables); err != nil || legacyTables != 0 {
		t.Fatalf("session_preferences still exists: count=%d err=%v", legacyTables, err)
	}
	repo := identitysqlite.New(db.DB)
	if name, email := repo.GitIdentity(ctx, owner); name != "Ada Commits" || email != "ada@users.noreply.github.com" {
		t.Fatalf("repo.GitIdentity after migration = (%q, %q)", name, email)
	}
}
