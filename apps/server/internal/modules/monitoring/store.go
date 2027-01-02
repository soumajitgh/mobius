package monitoring

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Store keeps one-minute rollups in SQLite so long ranges survive restarts.
// Use the migrated database from database.OpenSQLite.
type Store struct {
	db *gorm.DB
}

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

type rollup struct {
	key string
	Point
}

type metricRollupRecord struct {
	Series  string  `gorm:"column:series;primaryKey"`
	Bucket  int64   `gorm:"column:bucket;primaryKey"`
	Avg     float64 `gorm:"column:avg"`
	Max     float64 `gorm:"column:max"`
	Samples int     `gorm:"column:samples"`
}

func (metricRollupRecord) TableName() string { return "metric_rollups" }

func (s *Store) save(ctx context.Context, rows []rollup) error {
	if len(rows) == 0 {
		return nil
	}
	records := make([]metricRollupRecord, len(rows))
	for i, r := range rows {
		records[i] = metricRollupRecord{
			Series:  r.key,
			Bucket:  r.T,
			Avg:     r.Avg,
			Max:     r.Max,
			Samples: r.N,
		}
	}
	if err := s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "series"}, {Name: "bucket"}},
			UpdateAll: true,
		}).
		Create(&records).Error; err != nil {
		return fmt.Errorf("save metric rollup: %w", err)
	}
	return nil
}

// load returns rollups at or after since, oldest first, keyed by series.
func (s *Store) load(ctx context.Context, since int64) (map[string][]Point, error) {
	var records []metricRollupRecord
	if err := s.db.WithContext(ctx).
		Where("bucket >= ?", since).
		Order("bucket").
		Find(&records).Error; err != nil {
		return nil, err
	}
	out := make(map[string][]Point, len(records))
	for _, r := range records {
		out[r.Series] = append(out[r.Series], Point{
			T:   r.Bucket,
			Avg: r.Avg,
			Max: r.Max,
			N:   r.Samples,
		})
	}
	return out, nil
}

func (s *Store) prune(ctx context.Context, before int64) error {
	return s.db.WithContext(ctx).
		Where("bucket < ?", before).
		Delete(&metricRollupRecord{}).Error
}
