package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
	"golang.org/x/sys/unix"
)

const customDockerfile = ".mobius/Dockerfile"

type ProvisionRequest struct {
	ProjectID string
	Owner     uuid.UUID
}

// RepositoryCredentials resolves the owner's Git provider token for a remote.
// A nil result clones anonymously.
type RepositoryCredentials interface {
	RepositoryAuth(ctx context.Context, owner uuid.UUID, remote string) (*gitprovider.HTTPAuth, error)
}

type Provisioner struct {
	*Lifecycle
	Projects project.Manager
	Git      RepositoryCredentials
}

func activeStage(stage string) bool {
	return slices.Contains([]string{"initializing", "building"}, stage)
}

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
	if err := m.engine.RemoveImage(ctx, fmt.Sprintf("mobius/candidate/%s:build", id)); err != nil {
		return err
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
	progress.start(StepPrepare, "Preparing the project workspace")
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
		}
		_, dbErr := p.db.ExecContext(cleanup, `UPDATE sandboxes SET provision_stage=?,last_error=?,status=CASE WHEN image_id IS NULL THEN 'failed' ELSE 'ready' END,health=CASE WHEN image_id IS NOT NULL THEN 'healthy' ELSE 'unknown' END WHERE id=?`, stage, err.Error(), s.ID)
		err = errors.Join(err, dbErr)
	}()
	progress.done("Workspace ready")

	if pr.RepositoryURL == "" {
		progress.start(StepClone, "Initializing an empty repository")
	} else {
		progress.start(StepClone, "Preparing "+pr.RepositoryURL)
	}
	var auth *gitprovider.HTTPAuth
	if p.Git != nil && pr.RepositoryURL != "" {
		if auth, err = p.Git.RepositoryAuth(ctx, req.Owner, pr.RepositoryURL); err != nil {
			return nil, err
		}
		if auth != nil && auth.Header != "" {
			progress.redact(auth.Header)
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

	progress.start(StepBuild, "Inspecting base image "+BaseImageTag)
	base, err := p.engine.InspectImage(ctx, BaseImageTag)
	if err != nil {
		return nil, err
	}
	if err := validateRuntimeImage(base); err != nil {
		return nil, fmt.Errorf("unexpected Mobius base image configuration: %w", err)
	}
	progress.info("Using base image " + BaseImageTag + " " + shortID(base.ID))

	scratch := filepath.Join(p.workspace.ProjectRoot(pr.ID), "data", "builder")
	if err = os.MkdirAll(scratch, 0700); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp(scratch, "run-")
	if err != nil {
		return nil, err
	}
	source := filepath.Join(root, "source")
	if err = os.Mkdir(source, 0700); err != nil {
		return nil, err
	}
	if err = p.workspace.Snapshot(ctx, pr.ID, commit, source); err != nil {
		return nil, err
	}

	imageID := base.ID
	imageTag := BaseImageTag
	custom := false
	dockerfilePath := filepath.Join(source, filepath.FromSlash(customDockerfile))
	info, statErr := os.Lstat(dockerfilePath)
	switch {
	case statErr == nil && info.Mode().IsRegular():
		custom = true
		if _, err = p.db.ExecContext(ctx, "UPDATE sandboxes SET provision_stage='building' WHERE id=?", s.ID); err != nil {
			return nil, err
		}
		progress.info("Found " + customDockerfile + "; building project image")
		candidate := fmt.Sprintf("mobius/candidate/%s:build", pr.ID)
		baseArg := base.ID
		opts := client.ImageBuildOptions{
			Tags:       []string{candidate},
			Dockerfile: customDockerfile,
			BuildArgs:  map[string]*string{"MOBIUS_BASE": &baseArg},
			Remove:     true,
			Labels:     map[string]string{docker.ManagedLabel: "true", projectLabel: pr.ID},
		}
		if err = p.engine.BuildImageFromDir(ctx, source, opts, progress.info); err != nil {
			return nil, fmt.Errorf("build %s: %w", customDockerfile, err)
		}
		built, err := p.engine.InspectImage(ctx, candidate)
		if err != nil {
			return nil, err
		}
		if err := validateRuntimeImage(built); err != nil {
			return nil, fmt.Errorf("%s image does not satisfy runtime contract: %w", customDockerfile, err)
		}
		imageID = built.ID
		imageTag = "mobius/project/" + pr.ID + ":v1"
		progress.done("Built custom image " + shortID(imageID))
	case statErr == nil:
		return nil, fmt.Errorf("%s must be a regular file", customDockerfile)
	case !errors.Is(statErr, fs.ErrNotExist):
		return nil, statErr
	default:
		progress.done("No " + customDockerfile + " found; using " + BaseImageTag)
	}

	progress.start(StepPublish, "Publishing the project image")
	if err := p.publish(ctx, s, commit, base.ID, imageID, imageTag, custom); err != nil {
		return nil, err
	}
	published, err := p.Get(ctx, pr.ID)
	if err == nil {
		progress.done("Ready with " + published.ImageTag)
	}
	return published, err
}

func validateRuntimeImage(img image.InspectResponse) error {
	if img.Config == nil {
		return errors.New("image has no config")
	}
	if !slices.Equal([]string(img.Config.Entrypoint), []string{"/mobius-runner"}) {
		return errors.New(`image must keep ENTRYPOINT ["/mobius-runner"]`)
	}
	if img.Config.User != "mobius" {
		return errors.New("image must keep USER mobius")
	}
	if img.Config.WorkingDir != "/workspace" {
		return errors.New("image must keep WORKDIR /workspace")
	}
	if len(img.Config.Volumes) != 0 {
		return errors.New("image must not declare VOLUME directives")
	}
	return nil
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

func (p *Provisioner) publish(ctx context.Context, s *Sandbox, commit, base, imageID, tag string, custom bool) error {
	if custom {
		if err := p.engine.TagImage(ctx, imageID, tag); err != nil {
			return err
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	update, err := p.db.ExecContext(ctx, `UPDATE sandboxes SET image_id=?,image_tag=?,base_image_id=?,profile_id='',repository_commit=?,validation_json='',updated_at=?,provisioned_at=?,last_error='',status='ready',health='healthy',provision_stage='ready' WHERE id=? AND EXISTS(SELECT 1 FROM projects WHERE id=? AND deleted_at IS NULL)`, imageID, tag, base, commit, now, now, s.ID, s.ProjectID)
	if err == nil {
		var n int64
		n, err = update.RowsAffected()
		if err == nil && n != 1 {
			err = project.ErrNotFound
		}
	}
	if err != nil && custom {
		restore, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if s.ImageID != "" && s.ImageTag == tag {
			err = errors.Join(err, p.engine.TagImage(restore, s.ImageID, tag))
		} else {
			err = errors.Join(err, p.engine.RemoveImage(restore, tag))
		}
		return err
	}
	return err
}

// shortID abbreviates a commit, image or container ID for display.
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
