// Package environment orchestrates the Mobius Environment Agent.
package environment

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/runner"
)

const AgentID = "agent/environment"
const Suite = "development-v1"

var ErrInvalid = errors.New("invalid environment request")
var ErrConflict = errors.New("environment state conflict")
var ErrUnavailable = errors.New("environment agent unavailable")

type Input struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	ProfileID    string   `json:"profile_id"`
	Requirements []string `json:"requirements"`
}

func (i Input) Validate() error {
	if strings.TrimSpace(i.Name) == "" || len(i.Name) > 100 || len(i.Description) > 2048 || !llm.ValidID(i.ProfileID) || len(i.Requirements) == 0 || len(i.Requirements) > len(checks) {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, r := range i.Requirements {
		if _, ok := checks[r]; !ok || seen[r] {
			return fmt.Errorf("%w: unsupported or duplicate requirement %q", ErrInvalid, r)
		}
		seen[r] = true
	}
	return nil
}

type Version struct {
	ID            string `json:"id"`
	Owner         string `json:"-"`
	EnvironmentID string `json:"environment_id"`
	Number        int    `json:"version"`
	Parent        string `json:"parent_id,omitempty"`
	Input
	Base     string    `json:"base_image"`
	Checksum string    `json:"-"`
	Source   string    `json:"source_image"`
	Suite    string    `json:"suite"`
	Status   string    `json:"status"`
	Round    int       `json:"validation_round"`
	Repairs  int       `json:"repair_attempts"`
	Image    string    `json:"image_id,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Created  time.Time `json:"created_at"`
	Deadline time.Time `json:"deadline"`
}

func (v Version) Tag() string { return fmt.Sprintf("mobius/env/%s:v%d", v.EnvironmentID, v.Number) }
func (v Version) Terminal() bool {
	return slices.Contains([]string{"ready", "failed", "unhealthy", "cancelled"}, v.Status)
}

type Event struct {
	Sequence  int64     `json:"sequence"`
	Timestamp time.Time `json:"timestamp"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
}
type Store interface {
	Insert(context.Context, *Version) error
	Get(context.Context, string, string) (Version, error)
	List(context.Context, string) ([]Version, error)
	Dirty(context.Context) ([]Version, error)
	Clean(context.Context, string) error
	Pin(context.Context, string, string, string) error
	Save(context.Context, Version, string, string) error
	Cancel(context.Context, string, string) error
	Log(context.Context, string, string, string) error
	Events(context.Context, string, string, int64) ([]Event, error)
}
type Docker interface {
	Temporary(context.Context, string, string, bool) (string, error)
	VerifyTemporary(context.Context, string, string, string, string, bool) error
	Start(context.Context, string) error
	Operation(context.Context, string, runner.Operation) (runner.Result, error)
	Snapshot(context.Context, string, string) (string, error)
	Publish(context.Context, string, string) error
	Discard(context.Context, string) error
	Cleanup(context.Context, string, string) error
	LaunchProject(context.Context, string, string, string) (string, error)
}
type Call func(context.Context, runner.Operation) (runner.Result, error)
type AgentRun func(context.Context, string, Call) ([]string, error)
type Models func(context.Context, uuid.UUID, string, int) (AgentRun, error)
type Limits struct {
	Repairs           int `json:"repairs"`
	Rounds            int `json:"rounds"`
	Iterations        int `json:"iterations"`
	Minutes           int `json:"minutes"`
	CommandSeconds    int `json:"command_seconds"`
	MaxCommandSeconds int `json:"max_command_seconds"`
	Repeat            int `json:"repeat"`
}

func DefaultLimits() Limits {
	return Limits{Repairs: 3, Rounds: 4, Iterations: 30, Minutes: 30, CommandSeconds: 120, MaxCommandSeconds: 600, Repeat: 2}
}
func (l Limits) Valid() bool {
	return l.Repairs >= 0 && l.Rounds >= 1 && l.Iterations >= 1 && l.Minutes >= 1 && l.Minutes <= 1440 && l.CommandSeconds >= 1 && l.MaxCommandSeconds >= l.CommandSeconds && l.MaxCommandSeconds <= 600 && l.Repeat >= 1
}

type Base struct{ Image, Checksum string }

func LoadBase(path string) (Base, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Base{}, err
	}
	fields := strings.Fields(string(b))
	digest := regexp.MustCompile("^[a-f0-9]{64}$")
	if len(fields) != 2 || !strings.HasPrefix(fields[0], "sha256:") || !digest.MatchString(strings.TrimPrefix(fields[0], "sha256:")) || !digest.MatchString(fields[1]) {
		return Base{}, errors.New("invalid environment base manifest")
	}
	return Base{fields[0], fields[1]}, nil
}
