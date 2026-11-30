package postgres

import (
	"context"

	"gorm.io/gorm"
)

func Check(ctx context.Context, db *gorm.DB) error {
	var result int
	return db.WithContext(ctx).Raw("SELECT 1").Row().Scan(&result)
}
