package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox/builder"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
	"golang.org/x/sys/unix"
)

type ProvisionRequest struct {
	ProjectID, ProfileID string
	Owner                uuid.UUID
}

// RepositoryCredentials resolves the owner's Git provider token for a remote.
// A nil result clones anonymously.
type RepositoryCredentials interface {
	RepositoryAuth(ctx context.Context, owner uuid.UUID, remote string) (*gitprovider.HTTPAuth, error)
}

type Provisioner struct {
	*Lifecycle
	Projects project.Manager
	Profiles llm.ProfileResolver
	Git      RepositoryCredentials
}

func activeStage(stage string) bool {
	return slices.Contains([]string{"initializing", "building", "repairing", "validating"}, stage)
}

var errUnhealthy = errors.New("candidate exhausted its validation budget")

// The kernel releases this host-local lock on process exit. CLI and server
// processes share it without holding a SQLite write transaction during a build.
func (m *Lifecycle) lock(projectID string) (*os.File, error) {
	root := m.workspace.ProjectRoot(projectID)
	if root == "" {
		return nil, project.ErrInvalid
	}
	file, err := os.OpenFile(filepath.Join(filepath.Dir(root), ".provision.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("another provisioner owns the build slot: %w", err)
	}
	return file, nil
}

func (m *Lifecycle) cleanupBuild(ctx context.Context, id string) error {
	for _, kind := range []string{"builder", "validator"} {
		list, err := m.engine.Find(ctx, map[string]string{docker.ManagedLabel: "true", projectLabel: id, resourceLabel: kind})
		if err != nil {
			return err
		}
		for _, c := range list {
			if err := m.engine.Discard(ctx, c.ID); err != nil {
				return err
			}
		}
	}
	for round := 0; round < 4; round++ {
		if err := m.engine.RemoveImage(ctx, fmt.Sprintf("mobius/candidate/%s:attempt-%d", id, round)); err != nil {
			return err
		}
	}
	path := filepath.Join(m.workspace.ProjectRoot(id), "data", "builder")
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "run-") {
			if err := os.RemoveAll(filepath.Join(path, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Provisioner) Provision(ctx context.Context, req ProvisionRequest) (_ *Sandbox, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	pr, err := p.Projects.Get(ctx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	lock, err := p.lock(pr.ID)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	progress, err := p.startProgress(pr.ID)
	if err != nil {
		return nil, err
	}
	defer progress.Close()
	defer func() {
		if err != nil {
			state := StateFailed
			if ctx.Err() != nil {
				state = StateCancelled
			}
			progress.emit(ProgressEvent{State: state, Message: err.Error()})
		}
	}()
	progress.start(StepPrepare, 0, "Preparing the project workspace")
	ids, err := p.projectIDs(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if err = p.reconcileBuild(ctx, id); err != nil {
			return nil, err
		}
	}
	s, err := p.Initialize(ctx, pr.ID)
	if err != nil {
		return nil, err
	}
	claim, err := p.db.ExecContext(ctx, "UPDATE sandboxes SET provision_stage='initializing',repair_attempts=0,last_error='',status='provisioning' WHERE id=? AND EXISTS (SELECT 1 FROM projects WHERE id=? AND deleted_at IS NULL)", s.ID, pr.ID)
	if err != nil {
		return nil, err
	}
	if n, err := claim.RowsAffected(); err != nil {
		return nil, err
	} else if n != 1 {
		return nil, project.ErrNotFound
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		err = errors.Join(err, p.cleanupBuild(cleanup, pr.ID))
		if err == nil {
			return
		}
		stage := "failed"
		if ctx.Err() != nil {
			stage = "cancelled"
		} else if errors.Is(err, errUnhealthy) {
			stage = "unhealthy"
		}
		_, dbErr := p.db.ExecContext(cleanup, `UPDATE sandboxes SET provision_stage=?,last_error=?,status=CASE WHEN image_id IS NULL THEN 'failed' ELSE 'ready' END,health=CASE WHEN image_id IS NOT NULL THEN 'healthy' WHEN ?='unhealthy' THEN 'unhealthy' ELSE 'unknown' END WHERE id=?`, stage, err.Error(), stage, s.ID)
		err = errors.Join(err, dbErr)
	}()
	// Synchronize with any runtime mutation that completed before the stage claim.
	runtime, err := p.find(ctx, p.spec(s))
	if err != nil {
		return nil, err
	}
	if runtime.Running {
		if err = p.engine.Stop(ctx, runtime.ID); err != nil {
			return nil, err
		}
	}
	if runtime.ID != "" {
		if err = p.engine.Discard(ctx, runtime.ID); err != nil {
			return nil, err
		}
	}
	profile, err := p.Profiles.ResolveProfile(ctx, req.Owner, req.ProfileID)
	if err != nil {
		return nil, err
	}
	config, provider, err := builder.Config(profile)
	if err != nil {
		return nil, err
	}
	progress.redact(profile.Connection.APIKey)
	progress.info("Using LLM profile " + profile.Profile.Name + " (" + profile.Profile.Model + ")")
	progress.done("Workspace ready")
	if pr.RepositoryURL == "" {
		progress.start(StepClone, 0, "Initializing an empty repository")
	} else {
		progress.start(StepClone, 0, "Preparing "+pr.RepositoryURL)
	}
	var auth *gitprovider.HTTPAuth
	if p.Git != nil && pr.RepositoryURL != "" {
		if auth, err = p.Git.RepositoryAuth(ctx, req.Owner, pr.RepositoryURL); err != nil {
			return nil, err
		}
	}
	switch {
	case auth != nil:
		progress.info("Authenticating with the saved Git provider token")
	case pr.RepositoryURL != "":
		progress.info("Cloning without credentials")
	}
	commit, err := p.workspace.PrepareRepository(ctx, *pr, auth)
	if err != nil {
		return nil, err
	}
	if commit == "" {
		progress.done("Repository has no commits yet")
	} else {
		progress.done("Checked out " + shortID(commit))
	}
	progress.start(StepBuilder, 0, "Snapshotting the source for the builder")
	scratch := filepath.Join(p.workspace.ProjectRoot(pr.ID), "data", "builder")
	if err = os.MkdirAll(scratch, 0700); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp(scratch, "run-")
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	input, err := makeDir(root, "input")
	if err != nil {
		return nil, err
	}
	source, err := makeDir(root, "source")
	if err != nil {
		return nil, err
	}
	if err = p.workspace.Snapshot(ctx, pr.ID, commit, source); err != nil {
		return nil, err
	}
	checks, err := projectChecks(source)
	if err != nil {
		return nil, err
	}
	progress.info(fmt.Sprintf("Detected %d project checks from manifests", len(checks)))
	log, err := os.OpenFile(filepath.Join(p.workspace.LogsPath(pr.ID), "provisioning.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	setStage := func(stage string, round int) error {
		_, err := p.db.ExecContext(ctx, "UPDATE sandboxes SET provision_stage=?,repair_attempts=?,container_id=NULL WHERE id=?", stage, round, s.ID)
		if err == nil {
			_, err = fmt.Fprintf(log, "%s %s attempt=%d\n", time.Now().UTC().Format(time.RFC3339), stage, round)
		}
		return err
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	password := hex.EncodeToString(nonce[:])
	progress.redact(password)
	operator, _ := json.Marshal(map[string]string{"description": pr.Description, "instructions": pr.SetupInstructions, "commit": commit})
	for name, data := range map[string]string{"password": password, "key": profile.Connection.APIKey, "provider": provider, "model": profile.Profile.Model, "opencode.json": string(config), "prompt": builder.Setup + "\n" + string(operator)} {
		if err = os.WriteFile(filepath.Join(input, name), []byte(data), 0600); err != nil {
			return nil, err
		}
	}
	base, err := p.engine.InspectImage(ctx, BaseImageTag)
	if err != nil {
		return nil, err
	}
	if base.Config == nil || !slices.Equal([]string(base.Config.Entrypoint), []string{"/mobius-runner"}) || base.Config.User != "mobius" || len(base.Config.Volumes) != 0 {
		return nil, errors.New("unexpected Mobius base image configuration")
	}
	progress.info("Using base image " + BaseImageTag + " " + shortID(base.ID))
	spec := p.spec(s)
	spec.Name = "mobius-build-" + pr.ID
	spec.Labels[resourceLabel] = "builder"
	spec.ImageID = base.ID
	build, err := p.engine.CreateBuilder(ctx, spec, source, input)
	if err != nil {
		return nil, err
	}
	secrets := []string{profile.Connection.APIKey, password}
	progress.info("Created builder container " + shortID(build))
	checksum, err := p.engine.Audit(ctx, build, secrets)
	if err != nil {
		return nil, err
	}
	progress.done("Recorded runner checksum " + shortID(checksum))
	lastFailure := ""
	for round := 0; round < 4; round++ {
		stage := "building"
		if round > 0 {
			stage = "repairing"
		}
		if err = setStage(stage, round); err != nil {
			return nil, err
		}
		if round == 0 {
			progress.start(StepAgent, round, "OpenCode is installing the project's toolchain")
		} else {
			progress.start(StepAgent, round, fmt.Sprintf("OpenCode is repairing failed checks (repair %d of 3)", round))
		}
		if err = p.engine.Start(ctx, build); err != nil {
			return nil, err
		}
		if err = p.waitRunner(ctx, build, "builder-health"); err != nil {
			return nil, err
		}
		pre, err := p.probe(ctx, build, probe{Args: []string{"sh", "-ec", "/mobius-runner healthcheck && git --version && opencode --version && test -r /source && test -d /source"}})
		if err != nil || pre.Exit != 0 {
			return nil, errors.New("base toolchain precheck failed")
		}
		r, err := p.probe(ctx, build, probe{Args: []string{"/mobius-runner", "builder-turn"}})
		if err != nil || r.Exit != 0 {
			abort, done := context.WithTimeout(context.Background(), 3*time.Second)
			_, _ = p.probe(abort, build, probe{Args: []string{"/mobius-runner", "builder-abort"}})
			done()
			if err != nil {
				return nil, err
			}
			return nil, errors.New("OpenCode builder turn failed")
		}
		for _, secret := range secrets {
			if secret != "" && strings.Contains(r.Output, secret) {
				return nil, errors.New("builder handoff contains credential material")
			}
		}
		report, err := builder.ParseReport(r.Output)
		if err != nil {
			report = builder.Report{Status: "blocked", Summary: err.Error()}
		}
		if len(report.Tools) > 0 {
			progress.info("Agent reported tools: " + strings.Join(report.Tools, ", "))
		}
		if report.Status == "blocked" {
			progress.info("Agent is blocked: " + report.Summary)
		} else {
			progress.done(report.Summary)
		}
		if round == 0 {
			for _, tool := range report.Tools {
				version := "--version"
				switch tool {
				case "go":
					version = "version"
				case "java", "javac":
					version = "-version"
				}
				checks = append(checks, probe{Name: tool, Expected: "tool reports its installed version", Args: []string{tool, version}})
			}
			for _, check := range report.Checks {
				expected := "command exits successfully"
				if check.Contains != "" {
					expected += " and prints " + check.Contains
				}
				checks = append(checks, probe{Name: strings.Join(check.Args, " "), Dir: filepath.Join("repository", check.Directory), Args: check.Args, Expected: expected, Contains: check.Contains})
			}
		}
		if err = p.engine.Stop(ctx, build); err != nil {
			return nil, err
		}
		sum, err := p.engine.Audit(ctx, build, secrets)
		if err != nil {
			return nil, err
		}
		if sum != checksum {
			return nil, errors.New("trusted runner checksum changed")
		}
		if err = setStage("validating", round); err != nil {
			return nil, err
		}
		progress.start(StepValidate, round, "Snapshotting the candidate image")
		candidate := fmt.Sprintf("mobius/candidate/%s:attempt-%d", pr.ID, round)
		image, err := p.engine.Snapshot(ctx, build, candidate)
		if err != nil {
			return nil, err
		}
		img, err := p.engine.InspectImage(ctx, image)
		if err != nil {
			return nil, err
		}
		if img.Config == nil || img.Config.User != base.Config.User || img.Config.WorkingDir != "/workspace" || !slices.Equal(img.Config.Entrypoint, base.Config.Entrypoint) || len(img.Config.Cmd) != 0 || !slices.Equal(img.Config.Env, base.Config.Env) {
			return nil, errors.New("candidate runtime config differs from base")
		}
		work, err := makeDir(root, fmt.Sprintf("validation-%d", round))
		if err != nil {
			return nil, err
		}
		checkout, err := makeDir(work, "repository")
		if err != nil {
			return nil, err
		}
		if err = p.workspace.Snapshot(ctx, pr.ID, commit, checkout); err != nil {
			return nil, err
		}
		if err = p.workspace.RuntimeOwnership(pr.ID, work); err != nil {
			return nil, err
		}
		progress.info(fmt.Sprintf("Running %d checks in a fresh container", len(checks)+2))
		results, err := p.validate(ctx, s, image, work, checksum, checks)
		if err != nil {
			return nil, err
		}
		handoff := result{Name: "builder handoff", Output: report.Summary, Expected: "all required prerequisites installed"}
		if report.Status == "blocked" {
			handoff.Exit = 1
		}
		results = append(results, handoff)
		var failures []result
		var signature []string
		for i := range results {
			r := &results[i]
			for _, secret := range secrets {
				if secret != "" {
					r.Output = strings.ReplaceAll(r.Output, secret, "[redacted]")
				}
			}
			if r.Exit != 0 && !r.Advisory {
				failures = append(failures, *r)
				signature = append(signature, fmt.Sprintf("%s/%s=%d", r.Dir, r.Name, r.Exit))
			}
		}
		for _, r := range results {
			progress.check(r)
		}
		if len(failures) == 0 {
			progress.done(fmt.Sprintf("All required checks passed (%d run)", len(results)))
			progress.start(StepPublish, 0, "Publishing the project image")
			if err := p.publish(ctx, s, req.ProfileID, commit, base.ID, image, results); err != nil {
				return nil, err
			}
			published, err := p.Get(ctx, pr.ID)
			if err == nil {
				progress.done("Published " + published.ImageTag)
			}
			return published, err
		}
		fingerprint := strings.Join(signature, ", ")
		progress.info(fmt.Sprintf("%d checks failed: %s", len(failures), fingerprint))
		if _, err := fmt.Fprintf(log, "validation failed: %s\n", fingerprint); err != nil {
			return nil, err
		}
		if round == 3 || fingerprint == lastFailure {
			return nil, fmt.Errorf("%w: %s", errUnhealthy, fingerprint)
		}
		lastFailure = fingerprint
		diagnostics, _ := json.Marshal(failures)
		if err = os.WriteFile(filepath.Join(input, "prompt"), []byte(builder.Repair+"\n"+string(diagnostics)), 0600); err != nil {
			return nil, err
		}
	}
	return nil, errUnhealthy
}

// Reconcile the tag with SQLite after a crash between tagging and committing
// metadata. Holding the slot prevents recovery from touching a live build.
func (m *Lifecycle) recoverBuild(ctx context.Context, id string) (bool, error) {
	lock, err := m.lock(id)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	return false, m.reconcileBuild(ctx, id)
}

func (m *Lifecycle) reconcileBuild(ctx context.Context, id string) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if !activeStage(s.Stage) {
		if entries, err := os.ReadDir(filepath.Join(m.workspace.ProjectRoot(id), "data", "builder")); errors.Is(err, os.ErrNotExist) || (err == nil && len(entries) == 0) {
			return nil
		} else if err != nil {
			return err
		}
	}
	if activeStage(s.Stage) {
		tag := "mobius/project/" + id + ":v1"
		if s.ImageID == "" || s.ImageTag != tag {
			err = m.engine.RemoveImage(ctx, tag)
		} else {
			err = m.engine.TagImage(ctx, s.ImageID, tag)
		}
		if err != nil {
			return err
		}
	}
	if err = m.cleanupBuild(ctx, id); err != nil {
		return err
	}
	if activeStage(s.Stage) {
		_, err = m.db.ExecContext(ctx, `UPDATE sandboxes SET provision_stage='cancelled', last_error='provisioning process interrupted', status=CASE WHEN image_id IS NULL THEN 'failed' ELSE 'ready' END WHERE id=?`, s.ID)
	}
	return err
}

func (p *Provisioner) publish(ctx context.Context, s *Sandbox, profile, commit, base, image string, results []result) error {
	tag := "mobius/project/" + s.ProjectID + ":v1"
	if err := p.engine.TagImage(ctx, image, tag); err != nil {
		return err
	}
	payload, _ := json.Marshal(results)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	update, err := p.db.ExecContext(ctx, `UPDATE sandboxes SET image_id=?,image_tag=?,base_image_id=?,profile_id=?,repository_commit=?,validation_json=?,updated_at=?,provisioned_at=?,last_error='',status='ready',health='healthy',provision_stage='ready' WHERE id=? AND EXISTS(SELECT 1 FROM projects WHERE id=? AND deleted_at IS NULL)`, image, tag, base, profile, commit, string(payload), now, now, s.ID, s.ProjectID)
	if err == nil {
		var n int64
		n, err = update.RowsAffected()
		if err == nil && n != 1 {
			err = project.ErrNotFound
		}
	}
	if err != nil {
		restore, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if s.ImageID != "" && s.ImageTag == tag {
			err = errors.Join(err, p.engine.TagImage(restore, s.ImageID, tag))
		} else {
			err = errors.Join(err, p.engine.RemoveImage(restore, tag))
		}
		return err
	}
	return nil
}

// shortID abbreviates a commit, image or container ID for display.
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
