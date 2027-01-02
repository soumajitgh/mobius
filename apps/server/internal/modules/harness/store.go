package harness

import (
	"context"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// state is what the server remembers about one harness.
type state struct {
	Harness    string `gorm:"primaryKey"`
	AutoUpdate bool
	// CurrentVersion runs in new harness starts, and PreviousVersion ran
	// before it. Empty is the version the image bundles.
	CurrentVersion  string
	PreviousVersion string
	// LatestVersion is the newest stable version at the last check.
	LatestVersion string
	LastError     string
	CheckedAt     string
}

func (state) TableName() string { return "harness_versions" }

type rejection struct {
	Harness    string `gorm:"primaryKey"`
	Version    string `gorm:"primaryKey"`
	Reason     string
	RejectedAt string
}

func (rejection) TableName() string { return "harness_rejected_versions" }

func formatTime(t time.Time) string { return database.FormatTimestamp(t) }

func parseTime(s string) time.Time {
	t, _ := database.ParseTimestamp(s)
	return t
}

type store struct{ db *gorm.DB }

func (s store) load(ctx context.Context) ([]state, []rejection, error) {
	var states []state
	if err := s.db.WithContext(ctx).Find(&states).Error; err != nil {
		return nil, nil, err
	}
	var rejected []rejection
	err := s.db.WithContext(ctx).Find(&rejected).Error
	return states, rejected, err
}

// save writes a harness's state together with the version it rejects or
// accepts, if any.
func (s store) save(ctx context.Context, st state, reject *rejection, accept string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		upsert := tx.Clauses(clause.OnConflict{UpdateAll: true})
		if err := upsert.Select("*").Create(&st).Error; err != nil {
			return err
		}
		if reject != nil {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(reject).Error; err != nil {
				return err
			}
		}
		if accept != "" {
			return tx.Where("harness = ? AND version = ?", st.Harness, accept).Delete(&rejection{}).Error
		}
		return nil
	})
}
