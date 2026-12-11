package secretstore

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Store persists named secrets in SQLite, sealed at rest with AES-256-GCM.
// Store also implements Source so it can be registered directly in a Registry.
type Store struct {
	db  *sql.DB
	now func() time.Time

	mu   sync.RWMutex
	aead cipher.AEAD
}

// New creates a Store using db and a key derived from secret (>= 32 bytes).
func New(db *sql.DB, secret []byte) (*Store, error) {
	if db == nil {
		return nil, errors.New("secret store requires a database")
	}
	aead, err := newCipher(secret)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, aead: aead, now: time.Now}, nil
}

func (s *Store) cipher() cipher.AEAD {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.aead
}

// Set creates or replaces a secret. Non-managed callers cannot overwrite a
// managed secret (ErrManaged).
func (s *Store) Set(ctx context.Context, in SetInput) (Metadata, error) {
	target := in.target()
	if err := target.Validate(); err != nil {
		return Metadata{}, err
	}
	if err := ValidateName(in.Name); err != nil {
		return Metadata{}, err
	}
	if err := ValidateValue(in.Value); err != nil {
		return Metadata{}, err
	}

	var existingManaged bool
	var existingCreated string
	err := s.db.QueryRowContext(ctx,
		"SELECT managed, created_at FROM secrets WHERE owner_id=? AND scope=? AND scope_id=? AND name=?",
		target.OwnerID.String(), string(target.Scope), target.ScopeID, in.Name,
	).Scan(&existingManaged, &existingCreated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Metadata{}, fmt.Errorf("check existing secret: %w", err)
	}
	if err == nil && existingManaged && !in.Managed {
		return Metadata{}, ErrManaged
	}

	now := s.now().UTC()
	createdAt := now
	if err == nil && existingCreated != "" {
		if parsed, parseErr := time.Parse(time.RFC3339Nano, existingCreated); parseErr == nil {
			createdAt = parsed
		}
	}

	desc := normalizeDescription(in.Description)
	hint := Hint(in.Value)
	aad := rowAAD(target.OwnerID.String(), target.Scope, target.ScopeID, in.Name)
	sealed := s.cipher().Seal(nil, nil, []byte(in.Value), aad)

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO secrets (owner_id, scope, scope_id, name, description, value_hint, sealed_value, managed, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner_id, scope, scope_id, name) DO UPDATE SET
			description=excluded.description,
			value_hint=excluded.value_hint,
			sealed_value=excluded.sealed_value,
			managed=excluded.managed,
			updated_at=excluded.updated_at`,
		target.OwnerID.String(), string(target.Scope), target.ScopeID, in.Name,
		desc, hint, sealed, in.Managed,
		createdAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Metadata{}, fmt.Errorf("save secret: %w", err)
	}

	return Metadata{
		OwnerID:     target.OwnerID,
		Scope:       target.Scope,
		ScopeID:     target.ScopeID,
		Name:        in.Name,
		Description: desc,
		Hint:        hint,
		Managed:     in.Managed,
		CreatedAt:   createdAt,
		UpdatedAt:   now,
	}, nil
}

// Get retrieves and decrypts a single secret. Returns ErrNotFound when absent.
func (s *Store) Get(ctx context.Context, target ScopeTarget, name string) (Secret, error) {
	if err := target.Validate(); err != nil {
		return Secret{}, err
	}
	if !ValidName(name) {
		return Secret{}, ErrInvalidName
	}

	var m Metadata
	var sealed []byte
	var created, updated string
	err := s.db.QueryRowContext(ctx, `
		SELECT name, description, value_hint, sealed_value, managed, created_at, updated_at
		FROM secrets
		WHERE owner_id=? AND scope=? AND scope_id=? AND name=?`,
		target.OwnerID.String(), string(target.Scope), target.ScopeID, name,
	).Scan(&m.Name, &m.Description, &m.Hint, &sealed, &m.Managed, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Secret{}, ErrNotFound
	}
	if err != nil {
		return Secret{}, fmt.Errorf("load secret: %w", err)
	}

	m.OwnerID = target.OwnerID
	m.Scope = target.Scope
	m.ScopeID = target.ScopeID
	if m.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return Secret{}, fmt.Errorf("parse secret created_at: %w", err)
	}
	if m.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return Secret{}, fmt.Errorf("parse secret updated_at: %w", err)
	}

	aad := rowAAD(target.OwnerID.String(), target.Scope, target.ScopeID, m.Name)
	plain, err := s.cipher().Open(nil, nil, sealed, aad)
	if err != nil {
		return Secret{}, fmt.Errorf("decrypt secret %q: %w", m.Name, err)
	}
	value := string(plain)
	clear(plain)
	return Secret{Metadata: m, Value: value}, nil
}

// List returns metadata for every secret in target, ordered by name.
// It never decrypts secret values.
func (s *Store) List(ctx context.Context, target ScopeTarget) ([]Metadata, error) {
	if err := target.Validate(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, description, value_hint, managed, created_at, updated_at
		FROM secrets
		WHERE owner_id=? AND scope=? AND scope_id=?
		ORDER BY name`,
		target.OwnerID.String(), string(target.Scope), target.ScopeID,
	)
	if err != nil {
		return nil, fmt.Errorf("list secrets: %w", err)
	}
	defer rows.Close()

	var out []Metadata
	for rows.Next() {
		var m Metadata
		var created, updated string
		if err := rows.Scan(&m.Name, &m.Description, &m.Hint, &m.Managed, &created, &updated); err != nil {
			return nil, fmt.Errorf("scan secret metadata: %w", err)
		}
		m.OwnerID = target.OwnerID
		m.Scope = target.Scope
		m.ScopeID = target.ScopeID
		if m.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, fmt.Errorf("parse secret created_at: %w", err)
		}
		if m.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
			return nil, fmt.Errorf("parse secret updated_at: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate secrets: %w", err)
	}
	return out, nil
}

// Delete removes one non-managed secret. Returns ErrNotFound if absent or
// ErrManaged if the secret is managed by the server environment.
func (s *Store) Delete(ctx context.Context, target ScopeTarget, name string) error {
	if err := target.Validate(); err != nil {
		return err
	}
	if !ValidName(name) {
		return ErrInvalidName
	}

	var managed bool
	err := s.db.QueryRowContext(ctx,
		"SELECT managed FROM secrets WHERE owner_id=? AND scope=? AND scope_id=? AND name=?",
		target.OwnerID.String(), string(target.Scope), target.ScopeID, name,
	).Scan(&managed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check secret before delete: %w", err)
	}
	if managed {
		return ErrManaged
	}

	_, err = s.db.ExecContext(ctx,
		"DELETE FROM secrets WHERE owner_id=? AND scope=? AND scope_id=? AND name=?",
		target.OwnerID.String(), string(target.Scope), target.ScopeID, name,
	)
	if err != nil {
		return fmt.Errorf("delete secret: %w", err)
	}
	return nil
}

// DeleteScope removes all secrets (including managed ones) belonging to a
// project or session scope, e.g. when a project or session is deleted.
// It rejects ScopeUser to avoid accidental bulk deletion of account secrets.
func (s *Store) DeleteScope(ctx context.Context, target ScopeTarget) error {
	if err := target.Validate(); err != nil {
		return err
	}
	if target.Scope == ScopeUser {
		return fmt.Errorf("%w: DeleteScope only applies to project or session scopes", ErrInvalidScope)
	}
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM secrets WHERE owner_id=? AND scope=? AND scope_id=?",
		target.OwnerID.String(), string(target.Scope), target.ScopeID,
	)
	if err != nil {
		return fmt.Errorf("delete scope secrets: %w", err)
	}
	return nil
}

// SyncManaged synchronizes environment-managed user secrets for owner: it
// upserts every entry in values with managed=true and removes any previously
// managed user secrets absent from values. User-created (non-managed) secrets
// are never modified unless a managed secret explicitly takes their name.
func (s *Store) SyncManaged(ctx context.Context, owner uuid.UUID, values map[string]string, description string) error {
	if owner == uuid.Nil {
		return ErrInvalidOwner
	}
	names := make([]string, 0, len(values))
	for name, val := range values {
		if err := ValidateName(name); err != nil {
			return fmt.Errorf("managed secret %q: %w", name, err)
		}
		if err := ValidateValue(val); err != nil {
			return fmt.Errorf("managed secret %q: %w", name, err)
		}
		names = append(names, name)
	}
	slices.Sort(names)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin managed secret sync: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		"SELECT name FROM secrets WHERE owner_id=? AND scope=? AND scope_id='' AND managed=1",
		owner.String(), string(ScopeUser),
	)
	if err != nil {
		return fmt.Errorf("list managed secrets: %w", err)
	}
	var existing []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return fmt.Errorf("scan managed secret name: %w", err)
		}
		existing = append(existing, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate managed secrets: %w", err)
	}
	rows.Close()

	for _, name := range existing {
		if _, keep := values[name]; !keep {
			if _, err := tx.ExecContext(ctx,
				"DELETE FROM secrets WHERE owner_id=? AND scope=? AND scope_id='' AND name=? AND managed=1",
				owner.String(), string(ScopeUser), name,
			); err != nil {
				return fmt.Errorf("remove stale managed secret %q: %w", name, err)
			}
		}
	}

	now := s.now().UTC().Format(time.RFC3339Nano)
	desc := normalizeDescription(description)
	aead := s.cipher()
	for _, name := range names {
		val := values[name]
		sealed := aead.Seal(nil, nil, []byte(val), rowAAD(owner.String(), ScopeUser, "", name))
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO secrets (owner_id, scope, scope_id, name, description, value_hint, sealed_value, managed, created_at, updated_at)
			VALUES (?, ?, '', ?, ?, ?, ?, 1, ?, ?)
			ON CONFLICT (owner_id, scope, scope_id, name) DO UPDATE SET
				description=excluded.description,
				value_hint=excluded.value_hint,
				sealed_value=excluded.sealed_value,
				managed=1,
				updated_at=excluded.updated_at`,
			owner.String(), string(ScopeUser), name, desc, Hint(val), sealed, now, now,
		); err != nil {
			return fmt.Errorf("upsert managed secret %q: %w", name, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit managed secret sync: %w", err)
	}
	return nil
}

// Rekey decrypts every stored secret with the current key and re-encrypts it
// with a key derived from newSecret inside a single transaction.
func (s *Store) Rekey(ctx context.Context, newSecret []byte) error {
	next, err := newCipher(newSecret)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin secret rekey: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, "SELECT owner_id, scope, scope_id, name, sealed_value FROM secrets")
	if err != nil {
		return fmt.Errorf("read secrets for rekey: %w", err)
	}

	type row struct {
		ownerID string
		scope   Scope
		scopeID string
		name    string
		sealed  []byte
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.ownerID, &r.scope, &r.scopeID, &r.name, &r.sealed); err != nil {
			rows.Close()
			return fmt.Errorf("scan secret for rekey: %w", err)
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate secrets for rekey: %w", err)
	}
	rows.Close()

	now := s.now().UTC().Format(time.RFC3339Nano)
	for _, r := range all {
		aad := rowAAD(r.ownerID, r.scope, r.scopeID, r.name)
		plain, err := s.aead.Open(nil, nil, r.sealed, aad)
		if err != nil {
			return fmt.Errorf("decrypt secret %q during rekey: %w", r.name, err)
		}
		resealed := next.Seal(nil, nil, plain, aad)
		clear(plain)
		if _, err := tx.ExecContext(ctx,
			"UPDATE secrets SET sealed_value=?, updated_at=? WHERE owner_id=? AND scope=? AND scope_id=? AND name=?",
			resealed, now, r.ownerID, string(r.scope), r.scopeID, r.name,
		); err != nil {
			return fmt.Errorf("update rekeyed secret %q: %w", r.name, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit secret rekey: %w", err)
	}
	s.aead = next
	return nil
}

// Resolve implements Source. It loads secrets for req in precedence order:
// ScopeUser, then ScopeProject (if req.ProjectID != ""), then ScopeSession
// (if req.SessionID != ""). More specific scopes override broader ones.
func (s *Store) Resolve(ctx context.Context, req ResolveRequest) ([]ResolvedSecret, error) {
	if req.OwnerID == uuid.Nil {
		return nil, ErrInvalidOwner
	}

	targets := []ScopeTarget{UserScope(req.OwnerID)}
	if req.ProjectID != "" {
		targets = append(targets, ProjectScope(req.OwnerID, req.ProjectID))
	}
	if req.SessionID != "" {
		targets = append(targets, SessionScope(req.OwnerID, req.SessionID))
	}

	var resolved []ResolvedSecret
	for _, target := range targets {
		if err := target.Validate(); err != nil {
			return nil, err
		}
		bucket, err := s.loadScope(ctx, target)
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, bucket...)
	}
	return resolved, nil
}

func (s *Store) loadScope(ctx context.Context, target ScopeTarget) ([]ResolvedSecret, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, description, sealed_value
		FROM secrets
		WHERE owner_id=? AND scope=? AND scope_id=?
		ORDER BY name`,
		target.OwnerID.String(), string(target.Scope), target.ScopeID,
	)
	if err != nil {
		return nil, fmt.Errorf("resolve %s secrets: %w", target.Scope, err)
	}
	defer rows.Close()

	aead := s.cipher()
	var out []ResolvedSecret
	for rows.Next() {
		var name, desc string
		var sealed []byte
		if err := rows.Scan(&name, &desc, &sealed); err != nil {
			return nil, fmt.Errorf("scan %s secret: %w", target.Scope, err)
		}
		aad := rowAAD(target.OwnerID.String(), target.Scope, target.ScopeID, name)
		plain, err := aead.Open(nil, nil, sealed, aad)
		if err != nil {
			return nil, fmt.Errorf("decrypt %s secret %q: %w", target.Scope, name, err)
		}
		value := string(plain)
		clear(plain)
		out = append(out, ResolvedSecret{
			Name:        name,
			Value:       value,
			Description: desc,
			Origin:      string(target.Scope),
			Redact:      true,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate %s secrets: %w", target.Scope, err)
	}
	return out, nil
}
