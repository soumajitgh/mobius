package database

import (
	"net"
	"net/url"
	"strconv"

	"github.com/soumajitgh/mobius/server/internal/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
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
	return gorm.Open(postgres.Open(dsn.String()), &gorm.Config{DisableAutomaticPing: true})
}
