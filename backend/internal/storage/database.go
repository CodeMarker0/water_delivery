package storage

import (
	"context"
	"errors"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open is the only place that selects a SQL dialect. Never log the supplied DSN.
func Open(ctx context.Context, driver, dsn string) (*gorm.DB, error) {
	var dialector gorm.Dialector
	switch driver {
	case "postgres":
		dialector = postgres.Open(dsn)
	case "mysql":
		dialector = mysql.Open(dsn)
	default:
		return nil, errors.New("unsupported database driver")
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		TranslateError: true, Logger: logger.Default.LogMode(logger.Silent),
		DisableAutomaticPing: true,
	})
	if err != nil {
		return nil, errors.New("database initialization failed, check DB_DRIVER and DB_DSN")
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	pool.SetConnMaxLifetime(30 * time.Minute)
	if err = pool.PingContext(ctx); err != nil {
		pool.Close()
		return nil, errors.New("database is not reachable, check connection and credentials")
	}
	return db, nil
}
