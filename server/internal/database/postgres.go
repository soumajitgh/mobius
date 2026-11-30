package database

import (
	"context"
	"net"
	"net/url"
	"strconv"

	"github.com/soumajitgh/mobius/server/internal/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func Open(cfg config.Database) (*gorm.DB, error) {
	query := url.Values{}
	query.Set("dbname", cfg.Name)
	query.Set("sslmode", cfg.SSLMode)
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(cfg.User, cfg.Password),
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		RawQuery: query.Encode(),
	}
	return gorm.Open(postgres.Open(dsn.String()), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
}

func Check(ctx context.Context, db *gorm.DB) error {
	var result int
	return db.WithContext(ctx).Raw("SELECT 1").Row().Scan(&result)
}
