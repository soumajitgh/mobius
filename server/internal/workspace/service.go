// Package workspace manages owned project records.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

var (
	ErrNotFound     = errors.New("workspace not found")
	ErrInvalidInput = errors.New("invalid workspace input")
)

type Status string

const (
	Pending Status = "pending"
	Ready   Status = "ready"
)

type Workspace struct {
	ID            uuid.UUID
	UserID        uuid.UUID
	Name          string
	RepositoryURL *string
	Branch        *string
	Status        Status
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type CreateInput struct {
	Name          string
	RepositoryURL *string
	Branch        *string
}

type Store interface {
	Insert(context.Context, Workspace) error
	GetForUser(context.Context, uuid.UUID, uuid.UUID) (Workspace, error)
	ListForUser(context.Context, uuid.UUID, int, int) ([]Workspace, error)
}

type Service struct {
	store Store
}

func New(store Store) *Service { return &Service{store: store} }

func (s *Service) Create(ctx context.Context, userID uuid.UUID, input CreateInput) (Workspace, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		return Workspace{}, fmt.Errorf("%w: name must contain 1 to 100 printable characters", ErrInvalidInput)
	}
	if input.RepositoryURL != nil && !validRepository(*input.RepositoryURL) {
		return Workspace{}, fmt.Errorf("%w: repository_url must be an absolute HTTPS URL without credentials, query, or fragment", ErrInvalidInput)
	}
	if input.Branch != nil && (input.RepositoryURL == nil || !validBranch(*input.Branch)) {
		return Workspace{}, fmt.Errorf("%w: branch requires a repository URL and a valid Git branch name", ErrInvalidInput)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	record := Workspace{ID: uuid.New(), UserID: userID, Name: name, RepositoryURL: input.RepositoryURL,
		Branch: input.Branch, Status: Pending, CreatedAt: now, UpdatedAt: now}
	if err := s.store.Insert(ctx, record); err != nil {
		return Workspace{}, err
	}
	return record, nil
}

func (s *Service) GetForUser(ctx context.Context, userID, id uuid.UUID) (Workspace, error) {
	return s.store.GetForUser(ctx, userID, id)
}

func (s *Service) ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]Workspace, error) {
	limit, err := PageLimit(limit, offset)
	if err != nil {
		return nil, err
	}
	return s.store.ListForUser(ctx, userID, limit, offset)
}

func PageLimit(limit, offset int) (int, error) {
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 100 || offset < 0 {
		return 0, fmt.Errorf("%w: limit must be 1 to 100 and offset must be nonnegative", ErrInvalidInput)
	}
	return limit, nil
}

func validRepository(value string) bool {
	if len(value) > 2048 || strings.ContainsAny(value, "#\\") || strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || strings.ContainsFunc(u.Path, unicode.IsControl) {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.Zone() == "" && ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local")
}

func validBranch(value string) bool {
	if value == "" || len(value) > 255 || value == "@" || value == "HEAD" || strings.HasPrefix(value, "-") ||
		strings.HasSuffix(value, ".") || strings.Contains(value, "..") || strings.Contains(value, "@{") ||
		strings.ContainsAny(value, "~^:?*[\\") || strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return false
	}
	for part := range strings.SplitSeq(value, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}
