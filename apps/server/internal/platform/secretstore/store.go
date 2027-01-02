package secretstore

import (
	"context"
	"crypto/cipher"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Store persists named secrets in SQLite, sealed at rest with AES-256-GCM.
// Store also implements Source so it can be registered directly in a Registry.
type Store struct {
	db  *gorm.DB
	now func() time.Time

	mu   sync.RWMutex
	aead cipher.AEAD
}

type secretRecord struct {
	OwnerID     string `gorm:"column:owner_id;primaryKey"`
	Scope       string `gorm:"column:scope;primaryKey"`
	ScopeID     string `gorm:"column:scope_id;primaryKey"`
	Name        string `gorm:"column:name;primaryKey"`
	Description string `gorm:"column:description"`
	ValueHint   string `gorm:"column:value_hint"`
	SealedValue []byte `gorm:"column:sealed_value"`
	Managed     bool   `gorm:"column:managed"`
	CreatedAt   string `gorm:"column:created_at"`
	UpdatedAt   string `gorm:"column:updated_at"`
}

func (secretRecord) TableName() string { return "secrets" }

// New creates a Store using db and a key derived from secret (>= 32 bytes).
func New(db *gorm.DB, secret []byte) (*Store, error) {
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

	var meta Metadata
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing secretRecord
		err := tx.
			Select("managed, created_at").
			Where("owner_id = ? AND scope = ? AND scope_id = ? AND name = ?",
				target.OwnerID.String(), string(target.Scope), target.ScopeID, in.Name).
			Take(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check existing secret: %w", err)
		}
		if err == nil && existing.Managed && !in.Managed {
			return ErrManaged
		}

		now := s.now().UTC()
		createdAt := now
		if err == nil && existing.CreatedAt != "" {
			if parsed, parseErr := database.ParseTimestamp(existing.CreatedAt); parseErr == nil {
				createdAt = parsed
			}
		}

		desc := normalizeDescription(in.Description)
		hint := Hint(in.Value)
		aad := rowAAD(target.OwnerID.String(), target.Scope, target.ScopeID, in.Name)
		sealed := s.cipher().Seal(nil, nil, []byte(in.Value), aad)

		rec := secretRecord{
			OwnerID:     target.OwnerID.String(),
			Scope:       string(target.Scope),
			ScopeID:     target.ScopeID,
			Name:        in.Name,
			Description: desc,
			ValueHint:   hint,
			SealedValue: sealed,
			Managed:     in.Managed,
			CreatedAt:   database.FormatTimestamp(createdAt),
			UpdatedAt:   database.FormatTimestamp(now),
		}
		if err := tx.
			Clauses(clause.OnConflict{
				Columns: []clause.Column{
					{Name: "owner_id"}, {Name: "scope"}, {Name: "scope_id"}, {Name: "name"},
				},
				DoUpdates: clause.AssignmentColumns([]string{"description", "value_hint", "sealed_value", "managed", "updated_at"}),
			}).
			Create(&rec).Error; err != nil {
			return fmt.Errorf("save secret: %w", err)
		}

		meta = Metadata{
			OwnerID:     target.OwnerID,
			Scope:       target.Scope,
			ScopeID:     target.ScopeID,
			Name:        in.Name,
			Description: desc,
			Hint:        hint,
			Managed:     in.Managed,
			CreatedAt:   createdAt,
			UpdatedAt:   now,
		}
		return nil
	}); err != nil {
		return Metadata{}, err
	}

	return meta, nil
}

// Get retrieves and decrypts a single secret. Returns ErrNotFound when absent.
func (s *Store) Get(ctx context.Context, target ScopeTarget, name string) (Secret, error) {
	if err := target.Validate(); err != nil {
		return Secret{}, err
	}
	if !ValidName(name) {
		return Secret{}, ErrInvalidName
	}

	var rec secretRecord
	err := s.db.WithContext(ctx).
		Select("name, description, value_hint, sealed_value, managed, created_at, updated_at").
		Where("owner_id = ? AND scope = ? AND scope_id = ? AND name = ?",
			target.OwnerID.String(), string(target.Scope), target.ScopeID, name).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Secret{}, ErrNotFound
	}
	if err != nil {
		return Secret{}, fmt.Errorf("load secret: %w", err)
	}

	m := Metadata{
		OwnerID:     target.OwnerID,
		Scope:       target.Scope,
		ScopeID:     target.ScopeID,
		Name:        rec.Name,
		Description: rec.Description,
		Hint:        rec.ValueHint,
		Managed:     rec.Managed,
	}
	if m.CreatedAt, err = database.ParseTimestamp(rec.CreatedAt); err != nil {
		return Secret{}, fmt.Errorf("parse secret created_at: %w", err)
	}
	if m.UpdatedAt, err = database.ParseTimestamp(rec.UpdatedAt); err != nil {
		return Secret{}, fmt.Errorf("parse secret updated_at: %w", err)
	}

	aad := rowAAD(target.OwnerID.String(), target.Scope, target.ScopeID, m.Name)
	plain, err := s.cipher().Open(nil, nil, rec.SealedValue, aad)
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
	var recs []secretRecord
	if err := s.db.WithContext(ctx).
		Select("name, description, value_hint, managed, created_at, updated_at").
		Where("owner_id = ? AND scope = ? AND scope_id = ?",
			target.OwnerID.String(), string(target.Scope), target.ScopeID).
		Order("name").
		Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("list secrets: %w", err)
	}

	var out []Metadata
	for _, rec := range recs {
		m := Metadata{
			OwnerID:     target.OwnerID,
			Scope:       target.Scope,
			ScopeID:     target.ScopeID,
			Name:        rec.Name,
			Description: rec.Description,
			Hint:        rec.ValueHint,
			Managed:     rec.Managed,
		}
		var err error
		if m.CreatedAt, err = database.ParseTimestamp(rec.CreatedAt); err != nil {
			return nil, fmt.Errorf("parse secret created_at: %w", err)
		}
		if m.UpdatedAt, err = database.ParseTimestamp(rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("parse secret updated_at: %w", err)
		}
		out = append(out, m)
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

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rec secretRecord
		err := tx.
			Select("managed").
			Where("owner_id = ? AND scope = ? AND scope_id = ? AND name = ?",
				target.OwnerID.String(), string(target.Scope), target.ScopeID, name).
			Take(&rec).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("check secret before delete: %w", err)
		}
		if rec.Managed {
			return ErrManaged
		}

		if err := tx.
			Where("owner_id = ? AND scope = ? AND scope_id = ? AND name = ?",
				target.OwnerID.String(), string(target.Scope), target.ScopeID, name).
			Delete(&secretRecord{}).Error; err != nil {
			return fmt.Errorf("delete secret: %w", err)
		}
		return nil
	})
}

// DeleteScope removes all secrets (including managed ones) belonging to a
// project or session scope, e.g. when a project or session is deleted.
// It rejects ScopeUser to avoid accidental bulk deletion of account secrets.
func (s *Store) DeleteScope(ctx context.Context, target ScopeTarget) error {
	return DeleteScopeTx(s.db.WithContext(ctx), target)
}

// DeleteScopeTx removes all secrets for a project or session scope inside tx.
func DeleteScopeTx(tx *gorm.DB, target ScopeTarget) error {
	if err := target.Validate(); err != nil {
		return err
	}
	if target.Scope == ScopeUser {
		return fmt.Errorf("%w: DeleteScope only applies to project or session scopes", ErrInvalidScope)
	}
	if err := tx.
		Where("owner_id = ? AND scope = ? AND scope_id = ?",
			target.OwnerID.String(), string(target.Scope), target.ScopeID).
		Delete(&secretRecord{}).Error; err != nil {
		return fmt.Errorf("delete scope secrets: %w", err)
	}
	return nil
}

// DeleteScopeByIDTx removes all secrets for a project or session scope ID
// across owners inside tx. It rejects ScopeUser.
func DeleteScopeByIDTx(tx *gorm.DB, scope Scope, scopeID string) error {
	if scope != ScopeProject && scope != ScopeSession {
		return fmt.Errorf("%w: DeleteScopeByIDTx only applies to project or session scopes", ErrInvalidScope)
	}
	if scopeID == "" {
		return ErrInvalidScope
	}
	if err := tx.
		Where("scope = ? AND scope_id = ?", string(scope), scopeID).
		Delete(&secretRecord{}).Error; err != nil {
		return fmt.Errorf("delete %s scope secrets: %w", scope, err)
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

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing []string
		if err := tx.Model(&secretRecord{}).
			Where("owner_id = ? AND scope = ? AND scope_id = '' AND managed = 1", owner.String(), string(ScopeUser)).
			Pluck("name", &existing).Error; err != nil {
			return fmt.Errorf("list managed secrets: %w", err)
		}

		for _, name := range existing {
			if _, keep := values[name]; !keep {
				if err := tx.Where("owner_id = ? AND scope = ? AND scope_id = '' AND name = ? AND managed = 1",
					owner.String(), string(ScopeUser), name).
					Delete(&secretRecord{}).Error; err != nil {
					return fmt.Errorf("remove stale managed secret %q: %w", name, err)
				}
			}
		}

		now := database.FormatTimestamp(s.now())
		desc := normalizeDescription(description)
		aead := s.cipher()
		for _, name := range names {
			val := values[name]
			sealed := aead.Seal(nil, nil, []byte(val), rowAAD(owner.String(), ScopeUser, "", name))
			rec := secretRecord{
				OwnerID:     owner.String(),
				Scope:       string(ScopeUser),
				ScopeID:     "",
				Name:        name,
				Description: desc,
				ValueHint:   Hint(val),
				SealedValue: sealed,
				Managed:     true,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{
					{Name: "owner_id"}, {Name: "scope"}, {Name: "scope_id"}, {Name: "name"},
				},
				DoUpdates: clause.AssignmentColumns([]string{"description", "value_hint", "sealed_value", "managed", "updated_at"}),
			}).Create(&rec).Error; err != nil {
				return fmt.Errorf("upsert managed secret %q: %w", name, err)
			}
		}
		return nil
	})
}

// Rekey reseals every stored secret with newSecret inside an existing SQLite
// transaction. Used by offline key rotation alongside other encrypted tables.
func Rekey(ctx context.Context, tx *gorm.DB, oldSecret, newSecret []byte) error {
	from, err := newCipher(oldSecret)
	if err != nil {
		return err
	}
	to, err := newCipher(newSecret)
	if err != nil {
		return err
	}
	return resealSecrets(tx.WithContext(ctx), from, to, time.Now().UTC())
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

	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return resealSecrets(tx, s.aead, next, s.now().UTC())
	}); err != nil {
		return err
	}
	s.aead = next
	return nil
}

func resealSecrets(tx *gorm.DB, from, to cipher.AEAD, now time.Time) error {
	var all []secretRecord
	if err := tx.Select("owner_id, scope, scope_id, name, sealed_value").Find(&all).Error; err != nil {
		return fmt.Errorf("read secrets for rekey: %w", err)
	}

	stamp := database.FormatTimestamp(now)
	for _, r := range all {
		aad := rowAAD(r.OwnerID, Scope(r.Scope), r.ScopeID, r.Name)
		plain, err := from.Open(nil, nil, r.SealedValue, aad)
		if err != nil {
			return fmt.Errorf("decrypt secret %q during rekey: %w", r.Name, err)
		}
		resealed := to.Seal(nil, nil, plain, aad)
		clear(plain)
		if err := tx.Model(&secretRecord{}).
			Where("owner_id = ? AND scope = ? AND scope_id = ? AND name = ?",
				r.OwnerID, r.Scope, r.ScopeID, r.Name).
			Updates(map[string]any{"sealed_value": resealed, "updated_at": stamp}).Error; err != nil {
			return fmt.Errorf("update rekeyed secret %q: %w", r.Name, err)
		}
	}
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
	var recs []secretRecord
	if err := s.db.WithContext(ctx).
		Select("name, description, sealed_value").
		Where("owner_id = ? AND scope = ? AND scope_id = ?",
			target.OwnerID.String(), string(target.Scope), target.ScopeID).
		Order("name").
		Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("resolve %s secrets: %w", target.Scope, err)
	}

	aead := s.cipher()
	var out []ResolvedSecret
	for _, rec := range recs {
		aad := rowAAD(target.OwnerID.String(), target.Scope, target.ScopeID, rec.Name)
		plain, err := aead.Open(nil, nil, rec.SealedValue, aad)
		if err != nil {
			return nil, fmt.Errorf("decrypt %s secret %q: %w", target.Scope, rec.Name, err)
		}
		value := string(plain)
		clear(plain)
		out = append(out, ResolvedSecret{
			Name:        rec.Name,
			Value:       value,
			Description: rec.Description,
			Origin:      string(target.Scope),
			Redact:      true,
		})
	}
	return out, nil
}
