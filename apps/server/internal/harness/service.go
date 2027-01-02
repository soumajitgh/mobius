package harness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	// minimumAge is how long a version must have been published before it
	// installs automatically, so a bad release is usually withdrawn first.
	minimumAge = 24 * time.Hour
	// checkInterval is how often each harness is checked for a new version,
	// and retryInterval how soon after a check that failed.
	checkInterval = 24 * time.Hour
	retryInterval = 6 * time.Hour
	// startDelay keeps the first check out of the server's startup.
	startDelay = time.Minute
	tick       = time.Hour
)

var (
	ErrUnknown = errors.New("unknown harness")
	// ErrBusy reports a harness that is being updated.
	ErrBusy = errors.New("the harness is being updated")
	// ErrNoPrevious reports a harness without a version to go back to.
	ErrNoPrevious = errors.New("the harness has no previous version")

	errOldImage = errors.New("the sandbox image is too old to update harnesses. Rebuild or pull it")
)

type Options struct {
	DB *gorm.DB
	// Root is where versions are installed.
	Root    string
	Sandbox Sandbox
	// CheckRequest returns the start request that checks a harness kind.
	CheckRequest func(kind string) (protocol.StartRequest, error)
	// Source lists published versions; nil means npm and GitHub.
	Source Source
	Logger *zap.SugaredLogger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Service chooses the harness versions sessions run and keeps them current.
type Service struct {
	store        store
	root         string
	sandbox      Sandbox
	checkRequest func(kind string) (protocol.StartRequest, error)
	source       Source
	logger       *zap.SugaredLogger
	now          func() time.Time
	catalog      map[string]Entry
	// requests holds the harnesses to update now. A harness is busy from its
	// request until the update ends, so each waits here at most once.
	requests chan string

	// mu guards the fields below.
	mu            sync.Mutex
	states        map[string]state
	rejected      map[string]map[string]rejection
	busy          map[string]bool
	manualUpdates map[string][]UpdateInfo
	// bundled holds the versions in the sandbox image, once known.
	bundled map[string]string
	// leases counts the running harnesses of each version directory.
	leases map[string]int
}

// New loads the installed versions. Call it before any container starts and
// after interrupted install containers are gone.
func New(ctx context.Context, opts Options) (*Service, error) {
	if opts.DB == nil || opts.Root == "" || opts.Sandbox == nil || opts.CheckRequest == nil {
		return nil, errors.New("harness versions need a database, a directory, a sandbox and a check request")
	}
	catalog, err := Catalog()
	if err != nil {
		return nil, err
	}
	s := &Service{
		store: store{opts.DB}, root: opts.Root, sandbox: opts.Sandbox, checkRequest: opts.CheckRequest,
		source: opts.Source, logger: opts.Logger, now: opts.Now, catalog: catalog,
		requests: make(chan string, len(catalog)),
		states:   map[string]state{}, rejected: map[string]map[string]rejection{}, busy: map[string]bool{},
		bundled: map[string]string{}, leases: map[string]int{},
	}
	if s.source == nil {
		s.source = newRegistries()
	}
	if s.logger == nil {
		s.logger = zap.NewNop().Sugar()
	}
	if s.now == nil {
		s.now = time.Now
	}
	staging := filepath.Join(s.root, stagingDir)
	if err := os.RemoveAll(staging); err != nil {
		return nil, fmt.Errorf("clean harness directory: %w", err)
	}
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return nil, fmt.Errorf("create harness directory: %w", err)
	}
	if err := own(s.root); err != nil {
		return nil, fmt.Errorf("prepare harness directory: %w", err)
	}
	states, rejected, err := s.store.load(ctx)
	if err != nil {
		return nil, fmt.Errorf("load harness versions: %w", err)
	}
	for kind := range catalog {
		s.states[kind] = state{Harness: kind, AutoUpdate: true}
		s.rejected[kind] = map[string]rejection{}
	}
	for _, st := range states {
		if _, ok := catalog[st.Harness]; ok {
			s.states[st.Harness] = s.repair(st)
		}
	}
	for _, r := range rejected {
		if _, ok := catalog[r.Harness]; ok {
			s.rejected[r.Harness][r.Version] = r
		}
	}
	return s, nil
}

// repair drops versions that this release of the server blocks, and those whose
// directory is gone, such as after restoring a backup without them.
func (s *Service) repair(st state) state {
	usable := func(version string) bool {
		return s.installed(st.Harness, version) && !s.catalog[st.Harness].blocks(version)
	}
	if !usable(st.PreviousVersion) {
		st.PreviousVersion = ""
	}
	if !usable(st.CurrentVersion) {
		s.logger.Warnw("harness version is missing or blocked; using the previous one", "harness", st.Harness, "version", st.CurrentVersion)
		st.CurrentVersion, st.PreviousVersion, st.CheckedAt = st.PreviousVersion, "", ""
	}
	return st
}

func (s *Service) dir(kind, version string) string { return filepath.Join(s.root, kind, version) }

func (s *Service) installed(kind, version string) bool {
	if version == "" {
		return true
	}
	if !protocol.ValidHarnessVersion(version) {
		return false
	}
	info, err := os.Stat(filepath.Join(s.dir(kind, version), "bin"))
	return err == nil && info.IsDir()
}

// Run checks for new versions until ctx ends. It installs one at a time.
func (s *Service) Run(ctx context.Context) {
	s.readBundled(ctx)
	s.prune()
	timer := time.NewTimer(startDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case kind := <-s.requests:
			s.update(ctx, kind, true)
		case <-timer.C:
			for _, kind := range slices.Sorted(maps.Keys(s.catalog)) {
				if s.claimDue(kind) {
					s.update(ctx, kind, false)
				}
			}
			timer.Reset(tick)
		}
		s.prune()
	}
}

// claimDue marks a harness busy if its automatic check is due.
func (s *Service) claimDue(kind string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[kind]
	interval := checkInterval
	if st.LastError != "" {
		interval = retryInterval
	}
	if !st.AutoUpdate || s.busy[kind] || s.now().Sub(parseTime(st.CheckedAt)) < interval {
		return false
	}
	s.busy[kind] = true
	return true
}

// Update checks a harness for a new version now and installs it in the
// background. It also installs a version published in the last day, or one
// this server rejected before.
func (s *Service) Update(kind string) error { _, err := s.StartUpdate(kind); return err }

type UpdateInfo struct {
	ID, Status string
	CreatedAt  time.Time
}

// StartUpdate keeps the last 32 manual checks per harness in this process.
func (s *Service) StartUpdate(kind string) (UpdateInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.catalog[kind]; !ok {
		return UpdateInfo{}, ErrUnknown
	}
	if s.busy[kind] {
		return UpdateInfo{}, ErrBusy
	}
	if s.manualUpdates == nil {
		s.manualUpdates = map[string][]UpdateInfo{}
	}
	item := UpdateInfo{ID: nanoid.New(), Status: "running", CreatedAt: s.now().UTC()}
	records := append(s.manualUpdates[kind], item)
	s.manualUpdates[kind] = records[max(0, len(records)-32):]
	s.busy[kind] = true
	s.requests <- kind
	return item, nil
}

func (s *Service) UpdateInfo(kind, id string) (UpdateInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range s.manualUpdates[kind] {
		if item.ID == id {
			return item, true
		}
	}
	return UpdateInfo{}, false
}

// update installs the newest version of a busy harness. Manual updates skip
// the waiting time and earlier rejections.
func (s *Service) update(ctx context.Context, kind string, manual bool) {
	latest, version, err := s.installNewest(ctx, kind, manual)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, kind)
	var record *UpdateInfo
	if history := s.manualUpdates[kind]; manual && len(history) > 0 {
		record = &history[len(history)-1]
		record.Status = "failed"
	}
	if ctx.Err() != nil {
		return
	}
	st := s.states[kind]
	st.CheckedAt, st.LastError = formatTime(s.now()), ""
	if latest != "" {
		st.LatestVersion = latest
	}
	var reject *rejection
	accept := ""
	switch {
	case err != nil:
		s.logger.Warnw("update harness", "harness", kind, "version", version, "error", err)
		st.LastError = problem(version, err)
		var failed checkError
		if errors.As(err, &failed) {
			reject = &rejection{Harness: kind, Version: version, Reason: st.LastError, RejectedAt: st.CheckedAt}
		}
	case version != "":
		accept = version
		next := version
		if s.bundled[kind] == version {
			next = ""
		}
		st.PreviousVersion, st.CurrentVersion = st.CurrentVersion, next
		s.logger.Infow("updated harness", "harness", kind, "version", version)
	}
	if saveErr := s.commit(ctx, st, reject, accept); saveErr != nil {
		s.logger.Errorw("save harness version", "harness", kind, "version", version, "error", saveErr)
	} else if record != nil && err == nil {
		record.Status = "completed"
	}
}

// installNewest installs the newest version a harness should run. It returns
// the newest version published, and the one it installed or tried to, if any.
func (s *Service) installNewest(ctx context.Context, kind string, manual bool) (latest, version string, err error) {
	arch, err := s.readBundled(ctx)
	if err != nil {
		return "", "", err
	}
	entry := s.catalog[kind]
	releases, err := s.source.Releases(ctx, entry.Source, arch)
	if err != nil {
		return "", "", fmt.Errorf("list versions: %w", err)
	}
	releases = slices.DeleteFunc(releases, func(r Release) bool { return entry.blocks(r.Version) })
	if len(releases) == 0 {
		return "", "", errors.New("list versions: no release for this server's architecture")
	}
	latest = releases[0].Version
	now := s.now()
	s.mu.Lock()
	current, bundled := s.versionLocked(kind, s.states[kind].CurrentVersion), s.bundled[kind]
	rejected := maps.Clone(s.rejected[kind])
	s.mu.Unlock()
	i := slices.IndexFunc(releases, func(r Release) bool {
		_, bad := rejected[r.Version]
		return manual || !bad && now.Sub(r.Published) >= minimumAge
	})
	if i < 0 || !newer(releases[i].Version, current) {
		return latest, "", nil
	}
	release := releases[i]
	if release.Version == bundled {
		return latest, release.Version, nil
	}
	request, err := s.checkRequest(kind)
	if err != nil {
		return latest, release.Version, fmt.Errorf("prepare the check: %w", err)
	}
	request.HarnessVersion = release.Version
	before := now.Add(-minimumAge)
	if release.Published.After(before) {
		before = time.Time{}
	}
	return latest, release.Version, s.install(ctx, kind, release, before, request)
}

// readBundled refreshes the versions the sandbox image bundles.
func (s *Service) readBundled(ctx context.Context) (arch string, err error) {
	arch, bundled, err := s.sandbox.BaseHarnesses(ctx)
	if err != nil {
		return "", fmt.Errorf("inspect the sandbox image: %w", err)
	}
	s.mu.Lock()
	s.bundled = bundled
	s.mu.Unlock()
	for kind := range s.catalog {
		if !stable(bundled[kind]) {
			return "", errOldImage
		}
	}
	return arch, nil
}

// commit saves a harness's state and makes it current. s.mu is held.
func (s *Service) commit(ctx context.Context, st state, reject *rejection, accept string) error {
	if err := s.store.save(ctx, st, reject, accept); err != nil {
		return err
	}
	s.states[st.Harness] = st
	if reject != nil {
		s.rejected[st.Harness][reject.Version] = *reject
	}
	delete(s.rejected[st.Harness], accept)
	return nil
}

// versionLocked returns a version's number, resolving the empty bundled one.
// It is empty while the image's versions are unknown.
func (s *Service) versionLocked(kind, version string) string {
	if version == "" {
		return s.bundled[kind]
	}
	return version
}

// UsePrevious switches a harness back to the version it ran before and rejects
// the current one, so automatic updates do not install it again.
func (s *Service) UsePrevious(ctx context.Context, kind string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[kind]
	switch {
	case !ok:
		return ErrUnknown
	case s.busy[kind]:
		return ErrBusy
	case st.CurrentVersion == st.PreviousVersion:
		return ErrNoPrevious
	}
	return s.revertLocked(ctx, st, "You switched back from this version.")
}

func (s *Service) revertLocked(ctx context.Context, st state, reason string) error {
	reject := &rejection{Harness: st.Harness, Version: s.versionLocked(st.Harness, st.CurrentVersion), Reason: reason, RejectedAt: formatTime(s.now())}
	if reject.Version == "" {
		reject = nil
	}
	st.CurrentVersion, st.PreviousVersion = st.PreviousVersion, ""
	return s.commit(ctx, st, reject, "")
}

// SetAutoUpdate turns a harness's automatic updates on or off.
func (s *Service) SetAutoUpdate(ctx context.Context, kind string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[kind]
	if !ok {
		return ErrUnknown
	}
	st.AutoUpdate = on
	return s.commit(ctx, st, nil, "")
}

// Acquire returns the version a harness should start with, empty for the one
// the image bundles. The version stays installed until release is called.
func (s *Service) Acquire(kind string) (version string, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[kind]
	for _, version := range []string{st.CurrentVersion, st.PreviousVersion} {
		if s.installed(kind, version) {
			return version, s.leaseLocked(kind, version)
		}
	}
	return "", func() {}
}

// Fallback returns the version to try after failed did not start, and whether
// there is one.
func (s *Service) Fallback(kind, failed string) (version string, release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[kind]
	for _, version := range []string{st.CurrentVersion, st.PreviousVersion, ""} {
		if version != failed && s.installed(kind, version) {
			return version, s.leaseLocked(kind, version), true
		}
	}
	return "", nil, false
}

// Reject switches a harness back from a version that failed while the one
// Fallback returned worked.
func (s *Service) Reject(ctx context.Context, kind, failed, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.states[kind]
	if !ok || st.CurrentVersion != failed || st.PreviousVersion == failed {
		return nil // Another session already switched back.
	}
	s.logger.Warnw("switching back from a harness version that failed to start", "harness", kind, "version", failed, "reason", reason)
	st.LastError = fmt.Sprintf("Version %s could not start a session, so Mobius switched back. %s", s.versionLocked(kind, failed), reason)
	return s.revertLocked(ctx, st, st.LastError)
}

func (s *Service) leaseLocked(kind, version string) func() {
	if version == "" {
		return func() {}
	}
	dir := s.dir(kind, version)
	s.leases[dir]++
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.leases[dir]--; s.leases[dir] == 0 {
			delete(s.leases, dir)
		}
	})
}

// prune deletes versions that nothing runs and no switch back needs.
func (s *Service) prune() {
	s.mu.Lock()
	trash := filepath.Join(s.root, stagingDir)
	var removed []string
	for kind := range s.catalog {
		entries, err := os.ReadDir(filepath.Join(s.root, kind))
		if err != nil {
			continue // Nothing is installed yet.
		}
		st := s.states[kind]
		for _, entry := range entries {
			version, dir := entry.Name(), s.dir(kind, entry.Name())
			if version == st.CurrentVersion || version == st.PreviousVersion || s.leases[dir] > 0 {
				continue
			}
			// Moving it is quick; deleting it is not, and starts wait on mu.
			moved := filepath.Join(trash, "old-"+kind+"-"+version)
			if err := os.Rename(dir, moved); err != nil {
				s.logger.Warnw("remove old harness version", "harness", kind, "version", version, "error", err)
				continue
			}
			removed = append(removed, moved)
		}
	}
	s.mu.Unlock()
	for _, dir := range removed {
		if err := os.RemoveAll(dir); err != nil {
			s.logger.Warnw("remove old harness version", "directory", dir, "error", err)
		}
	}
}

// Status describes the version of one harness.
type Status struct {
	Harness string
	// Version is empty while the image's versions are unknown.
	Version string
	// Bundled is whether Version comes with the sandbox image.
	Bundled bool
	// Previous is the version UsePrevious switches to, when CanRevert is set.
	Previous  string
	CanRevert bool
	// Latest is the newest version published at the last check, and Rejected
	// is why this server does not install it automatically, if it does not.
	Latest   string
	Rejected string
	// Newer is whether Latest is newer than Version.
	Newer      bool
	AutoUpdate bool
	Updating   bool
	CheckedAt  time.Time
	Error      string
}

// Statuses describes every harness by kind.
func (s *Service) Statuses() map[string]Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Status, len(s.states))
	for kind, st := range s.states {
		status := Status{
			Harness: kind, Version: s.versionLocked(kind, st.CurrentVersion), Bundled: st.CurrentVersion == "",
			Previous: s.versionLocked(kind, st.PreviousVersion), CanRevert: st.CurrentVersion != st.PreviousVersion,
			Latest: st.LatestVersion, Rejected: s.rejected[kind][st.LatestVersion].Reason,
			AutoUpdate: st.AutoUpdate, Updating: s.busy[kind], CheckedAt: parseTime(st.CheckedAt), Error: st.LastError,
		}
		status.Newer = status.Latest != "" && status.Version != "" && newer(status.Latest, status.Version)
		out[kind] = status
	}
	return out
}

// problem explains a failed update in a sentence for the dashboard.
func problem(version string, err error) string {
	message := err.Error()
	if version != "" {
		message = fmt.Sprintf("version %s: %s", version, message)
	}
	message = strings.ToUpper(message[:1]) + message[1:]
	if len(message) > 600 {
		message = strings.ToValidUTF8(message[:600], "") + "…"
	}
	return message
}
