package harness

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	harnessmod "github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

// FakeClock provides a deterministic, thread-safe clock for tests.
type FakeClock struct {
	mu  sync.RWMutex
	now time.Time
}

func NewFakeClock(start time.Time) *FakeClock {
	return &FakeClock{now: start.UTC()}
}

func (c *FakeClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *FakeClock) Set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = at.UTC()
}

func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// FakeSandboxCatalog implements sandbox.Catalog in memory.
type FakeSandboxCatalog struct {
	mu     sync.RWMutex
	images map[string]sandbox.ImageStatus
	err    error
}

var _ sandbox.Catalog = (*FakeSandboxCatalog)(nil)

func NewFakeSandboxCatalog(images ...sandbox.ImageStatus) *FakeSandboxCatalog {
	m := make(map[string]sandbox.ImageStatus, len(images))
	for _, img := range images {
		m[img.Name] = img
	}
	return &FakeSandboxCatalog{images: m}
}

func (c *FakeSandboxCatalog) SetImages(images ...sandbox.ImageStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.images = make(map[string]sandbox.ImageStatus, len(images))
	for _, img := range images {
		c.images[img.Name] = img
	}
}

func (c *FakeSandboxCatalog) SetError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

func (c *FakeSandboxCatalog) HasImage(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.images[name]
	return ok
}

func (c *FakeSandboxCatalog) ImageStatuses(_ context.Context) ([]sandbox.ImageStatus, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.err != nil {
		return nil, c.err
	}
	names := make([]string, 0, len(c.images))
	for name := range c.images {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]sandbox.ImageStatus, 0, len(names))
	for _, name := range names {
		out = append(out, c.images[name])
	}
	return out, nil
}

// FakeHarnessSandbox implements harness.Sandbox without Docker containers.
type FakeHarnessSandbox struct {
	mu      sync.RWMutex
	arch    string
	bundled map[string]string
	runFn   func(ctx context.Context, dir string, use func(harnessmod.Exec, string) error) error
}

var _ harnessmod.Sandbox = (*FakeHarnessSandbox)(nil)

func NewFakeHarnessSandbox() *FakeHarnessSandbox {
	return &FakeHarnessSandbox{
		arch: "amd64",
		bundled: map[string]string{
			protocol.HarnessOpenCode:    "2.4.5",
			protocol.HarnessCodex:       "0.11.0",
			protocol.HarnessClaude:      "1.0.0",
			protocol.HarnessAntigravity: "1.0.0",
		},
	}
}

func (s *FakeHarnessSandbox) RunHarness(ctx context.Context, dir string, use func(harnessmod.Exec, string) error) error {
	s.mu.RLock()
	fn := s.runFn
	s.mu.RUnlock()
	if fn != nil {
		return fn(ctx, dir, use)
	}
	return nil
}

func (s *FakeHarnessSandbox) BaseHarnesses(_ context.Context) (string, map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.arch, maps.Clone(s.bundled), nil
}

// FakeHarnessSource implements harness.Source without calling npm or GitHub.
type FakeHarnessSource struct {
	mu       sync.RWMutex
	releases map[string][]harnessmod.Release
	err      error
}

var _ harnessmod.Source = (*FakeHarnessSource)(nil)

func NewFakeHarnessSource() *FakeHarnessSource {
	return &FakeHarnessSource{releases: map[string][]harnessmod.Release{}}
}

func (s *FakeHarnessSource) Releases(_ context.Context, origin harnessmod.Origin, _ string) ([]harnessmod.Release, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.err != nil {
		return nil, s.err
	}
	key := origin.Package
	if key == "" {
		key = origin.Repository
	}
	return slices.Clone(s.releases[key]), nil
}

// FakeLLMValidator implements llm.APIKeyValidator in memory.
type FakeLLMValidator struct {
	mu      sync.RWMutex
	models  map[string][]string
	rejects map[string]error
	fn      func(ctx context.Context, provider, key string) ([]string, error)
}

var _ llm.APIKeyValidator = (*FakeLLMValidator)(nil)

func NewFakeLLMValidator() *FakeLLMValidator {
	return &FakeLLMValidator{
		models: map[string][]string{
			"anthropic":  {"claude-sonnet-4-5"},
			"openai":     {"gpt-5"},
			"gemini":     {"gemini-2.5-pro"},
			"openrouter": {"anthropic/claude-sonnet-4-5"},
		},
		rejects: map[string]error{},
	}
}

func (v *FakeLLMValidator) SetValidateFunc(fn func(ctx context.Context, provider, key string) ([]string, error)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.fn = fn
}

func (v *FakeLLMValidator) RejectKey(key string, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err == nil {
		err = llm.ErrProviderRejected
	}
	v.rejects[key] = err
}

func (v *FakeLLMValidator) ValidateAPIKey(ctx context.Context, provider, key string) ([]string, error) {
	v.mu.RLock()
	fn := v.fn
	rejectErr := v.rejects[key]
	models := slices.Clone(v.models[provider])
	v.mu.RUnlock()
	if fn != nil {
		return fn(ctx, provider, key)
	}
	if rejectErr != nil {
		return nil, rejectErr
	}
	if len(models) == 0 {
		return nil, llm.ErrUnsupportedProvider
	}
	return models, nil
}

// FakeChatGPTAuth implements llm.ChatGPTAuthenticator without network OAuth.
type FakeChatGPTAuth struct {
	mu        sync.RWMutex
	signInFn  func(ctx context.Context, hostID string, previous *llm.OAuthTokens, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error)
	refreshFn func(ctx context.Context, current llm.OAuthTokens) (llm.OAuthTokens, error)
	revokeFn  func(ctx context.Context, current llm.OAuthTokens) error
}

var _ llm.ChatGPTAuthenticator = (*FakeChatGPTAuth)(nil)

func NewFakeChatGPTAuth() *FakeChatGPTAuth {
	return &FakeChatGPTAuth{}
}

func (a *FakeChatGPTAuth) SignIn(ctx context.Context, hostID string, previous *llm.OAuthTokens, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error) {
	a.mu.RLock()
	fn := a.signInFn
	a.mu.RUnlock()
	if fn != nil {
		return fn(ctx, hostID, previous, open, returnURL)
	}
	return llm.OAuthTokens{}, llm.ErrProviderUnavailable
}

func (a *FakeChatGPTAuth) Refresh(ctx context.Context, current llm.OAuthTokens) (llm.OAuthTokens, error) {
	a.mu.RLock()
	fn := a.refreshFn
	a.mu.RUnlock()
	if fn != nil {
		return fn(ctx, current)
	}
	return llm.OAuthTokens{}, llm.ErrProviderUnavailable
}

func (a *FakeChatGPTAuth) Revoke(ctx context.Context, current llm.OAuthTokens) error {
	a.mu.RLock()
	fn := a.revokeFn
	a.mu.RUnlock()
	if fn != nil {
		return fn(ctx, current)
	}
	return nil
}

// FakeContainers implements monitoring.Containers in memory.
type FakeContainers struct {
	mu      sync.RWMutex
	running []monitoring.Runtime
	stats   map[string]monitoring.Counters
	// runningErr and statsErrs are set by FailRunning and FailStats.
	runningErr error
	statsErrs  map[string]error
}

var _ monitoring.Containers = (*FakeContainers)(nil)

func NewFakeContainers() *FakeContainers {
	return &FakeContainers{stats: map[string]monitoring.Counters{}}
}

func (c *FakeContainers) SetRunning(running []monitoring.Runtime) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = slices.Clone(running)
}

func (c *FakeContainers) SetStats(containerID string, counters monitoring.Counters) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats[containerID] = counters
}

func (c *FakeContainers) Running(_ context.Context) ([]monitoring.Runtime, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.running), c.runningErr
}

func (c *FakeContainers) Stats(_ context.Context, containerID string) (monitoring.Counters, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.stats[containerID], c.statsErrs[containerID]
}
