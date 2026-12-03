package storage

import (
	"context"
	"database/sql"
	"errors"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

const (
	insertUserSQL = `
INSERT INTO users (login, password_hash)
VALUES ($1, $2)
RETURNING id`

	insertBalanceSQL = `
INSERT INTO balances (user_id, current_cents, withdrawn_cents)
VALUES ($1, 0, 0)`

	selectUserSQL = `
SELECT id, login, password_hash
FROM users
WHERE login = $1`
)

// Register создаёт пользователя и пустой баланс в одной транзакции.
func (s *PostgresStorage) Register(ctx context.Context, login, passwordHash string) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}

	var id int64
	err := s.withRetry(ctx, func(ctx context.Context) error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		if err = tx.QueryRowContext(ctx, insertUserSQL, login, passwordHash).Scan(&id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, insertBalanceSQL, id); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		if isUnique(err) {
			return 0, ErrConflict
		}
		s.logger().Error("register user", zap.String("login", login), zap.Error(err))
		return 0, err
	}
	return id, nil
}

// UserByLogin ищет пользователя по логину.
func (s *PostgresStorage) UserByLogin(ctx context.Context, login string) (model.User, error) {
	if err := s.ready(); err != nil {
		return model.User{}, err
	}

	var user model.User
	err := s.withRetry(ctx, func(ctx context.Context) error {
		err := s.db.QueryRowContext(ctx, selectUserSQL, login).Scan(&user.ID, &user.Login, &user.PasswordHash)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			s.logger().Error("find user", zap.String("login", login), zap.Error(err))
		}
		return model.User{}, err
	}
	return user, nil
}
