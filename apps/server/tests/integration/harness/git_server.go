package harness

import (
	"cmp"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitea"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/github"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitlab"
)

// GitServer is a local HTTPS server that answers the GitHub, GitLab and Gitea
// API calls Mobius makes, so tests run the real adapters without the network.
// It also serves clones of repositories that have a Dir.
// Wire it with WithGitProviders(server.Providers()...).
type GitServer struct {
	server *httptest.Server

	mu       sync.Mutex
	accounts map[string]GitAccount
	failure  int
	requests []GitRequest
}

// GitAccount is the account behind one access token.
type GitAccount struct {
	ID    int
	Login string
	// Scopes are the scopes the server reports for the token. Nil means it does
	// not report any, as GitHub does for tokens that are not classic ones and
	// older GitLab versions do for every token.
	Scopes    []string
	ExpiresAt time.Time
	// Revoked marks a token that GitLab still describes after its revocation.
	Revoked      bool
	Repositories []GitRepository
}

// GitRepository is a repository the account can read.
type GitRepository struct {
	Owner, Name, Description, DefaultBranch string
	Private, Archived, Fork                 bool
	UpdatedAt                               time.Time
	// Unreadable marks a repository whose details the token can see but whose
	// code it cannot read.
	Unreadable bool
	// PullRequests are its pull requests, most recently updated first.
	PullRequests []GitPullRequest
	// Dir is a bare repository to serve to git clone, see NewGitRemote.
	Dir string
}

// GitPullRequest is a pull request, or a merge request on GitLab.
type GitPullRequest struct {
	Number int
	Title  string
	// State is one of the gitprovider.PRState constants.
	State string
	// Head is the branch to merge into Base.
	Head, Base string
}

// GitRequest is one API call the server received.
type GitRequest struct {
	Path  string
	Query url.Values
	Token string
}

// NewGitServer starts a server without accounts. It stops with the test.
func NewGitServer(t *testing.T) *GitServer {
	t.Helper()
	s := &GitServer{accounts: map[string]GitAccount{}}

	// Each provider reads the token from its own header.
	githubToken := func(r *http.Request) string { return bearer(r, "Bearer ") }
	giteaToken := func(r *http.Request) string { return bearer(r, "token ") }
	gitlabToken := func(r *http.Request) string { return r.Header.Get("PRIVATE-TOKEN") }
	cloneToken := func(r *http.Request) string {
		_, password, _ := r.BasicAuth()
		return password
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /user", s.handle(githubToken, githubUser))
	mux.HandleFunc("GET /user/repos", s.handle(githubToken, githubRepositories))
	mux.HandleFunc("GET /repos/{owner}/{name}", s.handle(githubToken, oneRepository("pushed_at")))
	mux.HandleFunc("GET /repos/{owner}/{name}/pulls", s.handle(githubToken, githubPullRequests))
	mux.HandleFunc("GET /api/v4/user", s.handle(gitlabToken, gitlabUser))
	mux.HandleFunc("GET /api/v4/personal_access_tokens/self", s.handle(gitlabToken, gitlabTokenDetails))
	mux.HandleFunc("GET /api/v4/projects", s.handle(gitlabToken, gitlabProjects))
	mux.HandleFunc("GET /api/v4/projects/{path}", s.handle(gitlabToken, gitlabProject))
	mux.HandleFunc("GET /api/v4/projects/{path}/merge_requests", s.handle(gitlabToken, gitlabMergeRequests))
	mux.HandleFunc("GET /api/v1/user", s.handle(giteaToken, giteaUser))
	mux.HandleFunc("GET /api/v1/user/repos", s.handle(giteaToken, giteaRepositories))
	mux.HandleFunc("GET /api/v1/repos/{owner}/{name}", s.handle(giteaToken, oneRepository("updated_at")))
	mux.HandleFunc("GET /api/v1/repos/{owner}/{name}/pulls", s.handle(giteaToken, giteaPullRequests))
	mux.HandleFunc("GET /{owner}/{name}/{file...}", s.handle(cloneToken, serveClone))

	s.server = httptest.NewTLSServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

// Providers returns the real adapters with their default hosts, such as
// github.com, answered by this server.
func (s *GitServer) Providers() []gitprovider.Provider {
	hub, lab, tea := github.New(s.server.Client()), gitlab.New(s.server.Client()), gitea.New(s.server.Client())
	hub.APIBase, lab.APIBase, tea.APIBase = s.server.URL, s.server.URL+"/api/v4", s.server.URL+"/api/v1"
	return []gitprovider.Provider{hub, lab, tea}
}

// Host is the address to use as a self-hosted GitLab or Gitea host. Adapters
// from another GitServer's Providers can reach it too.
func (s *GitServer) Host() string { return s.server.Listener.Addr().String() }

// Certificate is the server's certificate in PEM form, for clients to trust.
func (s *GitServer) Certificate() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.server.Certificate().Raw}))
}

// SetAccount makes token valid for account, replacing what it meant before. An
// empty token stands for anonymous requests.
func (s *GitServer) SetAccount(token string, account GitAccount) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts[token] = account
}

// Revoke makes the server answer 401 for token.
func (s *GitServer) Revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.accounts, token)
}

// FailWith answers every request with status until it is called with 0.
func (s *GitServer) FailWith(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failure = status
}

// Close makes the server unreachable.
func (s *GitServer) Close() { s.server.Close() }

// Requests returns the API calls received so far for path, or all calls when
// path is empty.
func (s *GitServer) Requests(path string) []GitRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.requests), func(r GitRequest) bool {
		return path != "" && r.Path != path
	})
}

func (s *GitServer) handle(token func(*http.Request) string, respond func(http.ResponseWriter, *http.Request, GitAccount)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, GitRequest{Path: r.URL.Path, Query: r.URL.Query(), Token: token(r)})
		account, known := s.accounts[token(r)]
		failure := s.failure
		s.mu.Unlock()
		switch {
		case failure != 0:
			w.WriteHeader(failure)
		case !known:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			respond(w, r, account)
		}
	}
}

func bearer(r *http.Request, scheme string) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), scheme)
	return token
}

func githubUser(w http.ResponseWriter, _ *http.Request, a GitAccount) {
	if a.Scopes != nil {
		w.Header().Set("X-OAuth-Scopes", strings.Join(a.Scopes, ", "))
	}
	if !a.ExpiresAt.IsZero() {
		w.Header().Set("GitHub-Authentication-Token-Expiration", a.ExpiresAt.UTC().Format("2006-01-02 15:04:05 MST"))
	}
	writeJSON(w, map[string]any{"id": a.ID, "login": a.Login})
}

func githubRepositories(w http.ResponseWriter, r *http.Request, a GitAccount) {
	repos := a.Repositories
	if r.URL.Query().Get("sort") == "pushed" {
		repos = newestFirst(repos)
	}
	writePage(w, r, "per_page", repos, func(repo GitRepository) map[string]any {
		return hostedRepository(repo, "pushed_at")
	})
}

func gitlabUser(w http.ResponseWriter, _ *http.Request, a GitAccount) {
	writeJSON(w, map[string]any{"id": a.ID, "username": a.Login})
}

func gitlabTokenDetails(w http.ResponseWriter, _ *http.Request, a GitAccount) {
	if a.Scopes == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	details := map[string]any{"scopes": a.Scopes, "revoked": a.Revoked}
	if !a.ExpiresAt.IsZero() {
		details["expires_at"] = a.ExpiresAt.UTC().Format(time.DateOnly)
	}
	writeJSON(w, details)
}

func gitlabProjects(w http.ResponseWriter, r *http.Request, a GitAccount) {
	q := r.URL.Query()
	repos := a.Repositories
	if q.Get("order_by") == "last_activity_at" && q.Get("sort") == "desc" {
		repos = newestFirst(repos)
	}
	writePage(w, r, "per_page", repos, gitlabProjectView)
}

func gitlabProject(w http.ResponseWriter, r *http.Request, a GitAccount) {
	if repo, ok := findRepository(w, r, a); ok {
		writeJSON(w, gitlabProjectView(repo))
	}
}

func gitlabProjectView(repo GitRepository) map[string]any {
	visibility := "public"
	if repo.Private {
		visibility = "private"
	}
	project := map[string]any{
		"path_with_namespace": repo.Owner + "/" + repo.Name,
		"description":         repo.Description,
		"default_branch":      repo.DefaultBranch,
		"visibility":          visibility,
		"archived":            repo.Archived,
		"last_activity_at":    repo.UpdatedAt,
	}
	if repo.Fork {
		project["forked_from_project"] = map[string]any{"id": 1}
	}
	return project
}

func gitlabMergeRequests(w http.ResponseWriter, r *http.Request, a GitAccount) {
	repo, ok := findRepository(w, r, a)
	if !ok {
		return
	}
	branch := r.URL.Query().Get("source_branch")
	found := slices.DeleteFunc(slices.Clone(repo.PullRequests), func(pr GitPullRequest) bool {
		return branch != "" && pr.Head != branch
	})
	writePage(w, r, "per_page", found, func(pr GitPullRequest) map[string]any {
		state := pr.State
		if isOpen(pr) {
			state = "opened"
		}
		return map[string]any{
			"iid":           pr.Number,
			"title":         pr.Title,
			"state":         state,
			"draft":         pr.State == gitprovider.PRStateDraft,
			"web_url":       pullRequestURL(r, repo, "-/merge_requests", pr),
			"source_branch": pr.Head,
			"target_branch": pr.Base,
		}
	})
}

func giteaUser(w http.ResponseWriter, _ *http.Request, a GitAccount) {
	writeJSON(w, map[string]any{"id": a.ID, "login": a.Login})
}

func giteaRepositories(w http.ResponseWriter, r *http.Request, a GitAccount) {
	writePage(w, r, "limit", a.Repositories, func(repo GitRepository) map[string]any {
		return hostedRepository(repo, "updated_at")
	})
}

func githubPullRequests(w http.ResponseWriter, r *http.Request, a GitAccount) {
	// GitHub names the head branch together with its owner.
	writePullRequests(w, r, a, "per_page", "pull", func(repo GitRepository, pr GitPullRequest) bool {
		head := r.URL.Query().Get("head")
		return head == "" || head == repo.Owner+":"+pr.Head
	})
}

func giteaPullRequests(w http.ResponseWriter, r *http.Request, a GitAccount) {
	// Gitea cannot filter by head branch, so it lists every pull request.
	writePullRequests(w, r, a, "limit", "pulls", func(GitRepository, GitPullRequest) bool { return true })
}

// writePullRequests answers with the pull request shape GitHub and Gitea share.
// Both list only open pull requests unless asked for all.
func writePullRequests(w http.ResponseWriter, r *http.Request, a GitAccount, sizeParam, urlPart string, match func(GitRepository, GitPullRequest) bool) {
	repo, ok := findRepository(w, r, a)
	if !ok {
		return
	}
	found := slices.DeleteFunc(slices.Clone(repo.PullRequests), func(pr GitPullRequest) bool {
		return !match(repo, pr) || r.URL.Query().Get("state") != "all" && !isOpen(pr)
	})
	writePage(w, r, sizeParam, found, func(pr GitPullRequest) map[string]any {
		out := map[string]any{
			"number":    pr.Number,
			"title":     pr.Title,
			"state":     "closed",
			"draft":     pr.State == gitprovider.PRStateDraft,
			"merged_at": nil,
			"html_url":  pullRequestURL(r, repo, urlPart, pr),
			"head":      map[string]any{"ref": pr.Head},
			"base":      map[string]any{"ref": pr.Base},
		}
		if isOpen(pr) {
			out["state"] = "open"
		}
		if pr.State == gitprovider.PRStateMerged {
			out["merged_at"] = repo.UpdatedAt
		}
		return out
	})
}

func isOpen(pr GitPullRequest) bool {
	return pr.State == gitprovider.PRStateOpen || pr.State == gitprovider.PRStateDraft
}

func pullRequestURL(r *http.Request, repo GitRepository, part string, pr GitPullRequest) string {
	return "https://" + r.Host + "/" + repo.Owner + "/" + repo.Name + "/" + part + "/" + strconv.Itoa(pr.Number)
}

// findRepository returns the repository named in the request path, or answers
// 404 as every provider does for one the token cannot see.
func findRepository(w http.ResponseWriter, r *http.Request, a GitAccount) (GitRepository, bool) {
	path := cmp.Or(r.PathValue("path"), r.PathValue("owner")+"/"+strings.TrimSuffix(r.PathValue("name"), ".git"))
	for _, repo := range a.Repositories {
		if repo.Owner+"/"+repo.Name == path {
			return repo, true
		}
	}
	w.WriteHeader(http.StatusNotFound)
	return GitRepository{}, false
}

// oneRepository answers with a repository in the shape GitHub and Gitea share.
func oneRepository(updated string) func(http.ResponseWriter, *http.Request, GitAccount) {
	return func(w http.ResponseWriter, r *http.Request, a GitAccount) {
		if repo, ok := findRepository(w, r, a); ok {
			writeJSON(w, hostedRepository(repo, updated))
		}
	}
}

// serveClone serves the files of a bare repository, which is all Git needs to
// clone it.
func serveClone(w http.ResponseWriter, r *http.Request, a GitAccount) {
	repo, ok := findRepository(w, r, a)
	if !ok {
		return
	}
	if repo.Dir == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	http.ServeFileFS(w, r, os.DirFS(repo.Dir), r.PathValue("file"))
}

// hostedRepository is the repository shape GitHub and Gitea share.
func hostedRepository(repo GitRepository, updated string) map[string]any {
	return map[string]any{
		"name":           repo.Name,
		"owner":          map[string]any{"login": repo.Owner},
		"description":    repo.Description,
		"default_branch": repo.DefaultBranch,
		"private":        repo.Private,
		"archived":       repo.Archived,
		"fork":           repo.Fork,
		"permissions":    map[string]any{"pull": !repo.Unreadable, "push": !repo.Unreadable},
		updated:          repo.UpdatedAt,
	}
}

func newestFirst(repos []GitRepository) []GitRepository {
	return slices.SortedStableFunc(slices.Values(repos), func(a, b GitRepository) int {
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
}

// writePage writes the requested page, 30 items long unless the query says
// otherwise.
func writePage[T any](w http.ResponseWriter, r *http.Request, sizeParam string, items []T, view func(T) map[string]any) {
	size, _ := strconv.Atoi(r.URL.Query().Get(sizeParam))
	size = cmp.Or(size, 30)
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	start := min((max(page, 1)-1)*size, len(items))
	out := []map[string]any{}
	for _, item := range items[start:min(start+size, len(items))] {
		out = append(out, view(item))
	}
	writeJSON(w, out)
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
