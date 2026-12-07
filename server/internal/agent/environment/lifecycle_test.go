package environment_test

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	env "github.com/soumajitgh/mobius/server/internal/agent/environment"
	"github.com/soumajitgh/mobius/server/internal/runner"
)

type lifecycleDocker struct {
	env.Docker
	published string
}

func (d *lifecycleDocker) Temporary(_ context.Context, _, image string, _ bool) (string, error) {
	return image, nil
}
func (d *lifecycleDocker) VerifyTemporary(context.Context, string, string, string, string, bool) error {
	return nil
}
func (d *lifecycleDocker) Start(context.Context, string) error           { return nil }
func (d *lifecycleDocker) Discard(context.Context, string) error         { return nil }
func (d *lifecycleDocker) Cleanup(context.Context, string, string) error { return nil }
func (d *lifecycleDocker) Snapshot(context.Context, string, string) (string, error) {
	return "candidate", nil
}
func (d *lifecycleDocker) Publish(_ context.Context, image, _ string) error {
	d.published = image
	return nil
}

var challenge = regexp.MustCompile(`[a-f0-9]{8}-[a-f0-9-]{27}`)

func (d *lifecycleDocker) Operation(_ context.Context, id string, op runner.Operation) (runner.Result, error) {
	if op.Tool == "health" {
		return runner.Result{Output: "ok"}, nil
	}
	if id == "candidate" && strings.Contains(op.Command, "javac") {
		return runner.Result{ExitCode: 127, Stderr: "javac missing"}, nil
	}
	return runner.Result{Output: challenge.FindString(op.Command)}, nil
}

func TestRepairLimitAndCancellation(t *testing.T) {
	for _, cancelBuild := range []bool{false, true} {
		s, owner := registry(t)
		entered := make(chan struct{})
		models := func(context.Context, uuid.UUID, string, int) (env.AgentRun, error) {
			return func(ctx context.Context, _ string, _ env.Call) ([]string, error) {
				if cancelBuild {
					close(entered)
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return nil, nil
			}, nil
		}
		d := new(lifecycleDocker)
		m, err := env.New(t.Context(), s, d, models, env.Base{Image: "base", Checksum: "checksum"}, env.DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		v, err := m.Create(t.Context(), owner, "", env.Input{Name: "Java", ProfileID: "test", Requirements: []string{"java-21"}})
		if err != nil {
			t.Fatal(err)
		}
		if cancelBuild {
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("agent did not start")
			}
			if err = m.Cancel(t.Context(), uuid.NewString(), v.ID); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal(err)
			}
			for range 2 {
				if err = m.Cancel(t.Context(), v.Owner, v.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		final := waitVersion(t, s, v)
		m.Close()
		if cancelBuild && final.Status != "cancelled" {
			t.Fatal(final)
		}
		if !cancelBuild && (final.Status != "unhealthy" || final.Round != 2 || final.Repairs != 1) {
			t.Fatal(final)
		}
		if d.published != "" {
			t.Fatal("published an invalid build")
		}
		events, err := s.Events(t.Context(), v.Owner, v.ID, 0)
		if err != nil || len(events) < 2 {
			t.Fatal(events, err)
		}
		tail, err := s.Events(t.Context(), v.Owner, v.ID, events[len(events)-2].Sequence)
		if err != nil || len(tail) != 1 || tail[0].Message != final.Status {
			t.Fatal(tail, err)
		}
	}
}

func TestRecoverPublication(t *testing.T) {
	s, owner := registry(t)
	ctx := t.Context()
	v := env.Version{ID: uuid.NewString(), EnvironmentID: uuid.NewString(), Owner: owner.String(), Status: "pending", Created: time.Now(), Deadline: time.Now().Add(time.Hour)}
	if err := s.Insert(ctx, &v); err != nil {
		t.Fatal(err)
	}
	v.Image = "validated-image"
	v.Status = "validating"
	if err := s.Save(ctx, v, "pending", "publication claimed"); err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(ctx, v.Owner, v.ID); !errors.Is(err, env.ErrConflict) {
		t.Fatal(err)
	}
	d := new(lifecycleDocker)
	m, err := env.New(ctx, s, d, func(context.Context, uuid.UUID, string, int) (env.AgentRun, error) {
		return nil, errors.New("unexpected model call")
	}, env.Base{}, env.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	got, err := s.Get(ctx, v.Owner, v.ID)
	if err != nil || got.Status != "ready" || got.Image != d.published {
		t.Fatal(got, err)
	}
	dirty, err := s.Dirty(ctx)
	if err != nil || len(dirty) != 0 {
		t.Fatal(dirty, err)
	}
}
