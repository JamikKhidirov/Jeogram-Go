package database

import (
	"context"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/jeogram/messenger/internal/config"
	"github.com/rs/zerolog/log"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/plugin/dbresolver"
)

// primaryRegistry хранит primary-only GORM-подключение для каждого *gorm.DB,
// к которому подключён dbresolver. Нужен для AutoMigrate, версионированных
// миграций и DDL-обслуживания партиций: dbresolver отправляет SELECT-запросы
// на реплики, а проверка применённых миграций — это SELECT.
var primaryRegistry sync.Map // map[*gorm.DB]*gorm.DB

// Primary возвращает primary-only подключение для db. Если реплики не
// настроены (или db не зарегистрирован), возвращается сам db.
func Primary(db *gorm.DB) *gorm.DB {
	if db == nil {
		return nil
	}
	if p, ok := primaryRegistry.Load(db); ok {
		if primary, ok := p.(*gorm.DB); ok && primary != nil {
			return primary
		}
	}
	return db
}

// RegisterPrimary связывает db с primary-only подключением.
func RegisterPrimary(db, primary *gorm.DB) {
	if db == nil || primary == nil || db == primary {
		return
	}
	primaryRegistry.Store(db, primary)
}

// NewPostgres opens a GORM connection to PostgreSQL with sane pool settings.
// If cfg.Replicas is non-empty, reachable read replicas are registered through
// gorm dbresolver: writes always go to the primary, SELECTs are balanced
// randomly between reachable replicas. Unreachable replicas are skipped with a
// warning so a replica outage never takes the primary offline.
func NewPostgres(ctx context.Context, cfg config.PostgresConfig, debug bool) (*gorm.DB, error) {
	logLevel := logger.Warn
	if debug {
		logLevel = logger.Info
	}
	gormCfg := &gorm.Config{
		Logger:                                   logger.Default.LogMode(logLevel),
		DisableForeignKeyConstraintWhenMigrating: false,
	}

	db, err := gorm.Open(postgres.Open(cfg.DSN()), gormCfg)
	if err != nil {
		return nil, err
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	configurePool(sqlDB)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		return nil, err
	}

	// Primary-only GORM handle sharing the same connection pool. It bypasses
	// dbresolver callbacks and is used for migrations/partition DDL.
	primary, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, err
	}
	RegisterPrimary(db, primary)

	replicaDSNs := cfg.ReplicaDSNs()
	if len(replicaDSNs) == 0 {
		return db, nil
	}

	replicas := make([]gorm.Dialector, 0, len(replicaDSNs))
	for i, dsn := range replicaDSNs {
		if err := pingPostgresDSN(ctx, dsn); err != nil {
			log.Warn().Err(err).Int("replica_index", i).Msg("read replica unavailable; skipping")
			continue
		}
		replicas = append(replicas, postgres.Open(dsn))
		log.Info().Int("replica_index", i).Msg("read replica registered")
	}
	if len(replicas) == 0 {
		log.Warn().Msg("no reachable read replicas; all queries will use primary")
		return db, nil
	}
	if err := db.Use(dbresolver.Register(dbresolver.Config{
		Replicas: replicas,
		Policy:   dbresolver.RandomPolicy{},
	})); err != nil {
		return nil, err
	}
	return db, nil
}

func pingPostgresDSN(ctx context.Context, dsn string) error {
	probe, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return err
	}
	sqlDB, err := probe.DB()
	if err != nil {
		return err
	}
	configurePool(sqlDB)
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		_ = sqlDB.Close()
		return err
	}
	// dbresolver откроет собственный пул по этому DSN; пробный пул закрываем.
	return sqlDB.Close()
}

func configurePool(sqlDB interface {
	SetMaxOpenConns(int)
	SetMaxIdleConns(int)
	SetConnMaxLifetime(time.Duration)
}) {
	sqlDB.SetMaxOpenConns(25)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(5 * time.Minute)
}

// NewSQLite opens a GORM connection to a local SQLite file (для локальной
// разработки и smoke-тестов без внешней инфраструктуры).
func NewSQLite(path string, debug bool) (*gorm.DB, error) {
	logLevel := logger.Silent
	if debug {
		logLevel = logger.Info
	}
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	return db, nil
}
