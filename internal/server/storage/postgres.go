package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/retry"
)

const dbTimeout = 5 * time.Second

var errNoDB = errors.New("database is not configured")

// PostgresStorage выполняет запросы к схеме лояльности.
type PostgresStorage struct {
	db  *sql.DB
	log *zap.Logger
}

// NewPostgres применяет миграции и возвращает хранилище.
func NewPostgres(db *sql.DB, log *zap.Logger) (*PostgresStorage, error) {
	if db == nil {
		return nil, errNoDB
	}
	if log == nil {
		log = zap.NewNop()
	}
	if err := migrate(db); err != nil {
		return nil, err
	}
	return &PostgresStorage{db: db, log: log}, nil
}

func (s *PostgresStorage) ready() error {
	if s == nil || s.db == nil {
		return errNoDB
	}
	return nil
}

func (s *PostgresStorage) logger() *zap.Logger {
	if s == nil || s.log == nil {
		return zap.NewNop()
	}
	return s.log
}

func (s *PostgresStorage) withRetry(ctx context.Context, fn func(context.Context) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	attempt := 0
	return retry.Do(ctx, func() error {
		attempt++
		attemptCtx, cancel := context.WithTimeout(ctx, dbTimeout)
		defer cancel()

		err := fn(attemptCtx)
		if err == nil || !retry.Postgres(err) {
			return err
		}
		s.logger().Warn("retriable database error", zap.Int("attempt", attempt), zap.Error(err))
		return retry.Retriable(err)
	})
}

var _ Storage = (*PostgresStorage)(nil)
