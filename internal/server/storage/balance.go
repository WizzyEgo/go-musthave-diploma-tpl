package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

const (
	selectBalanceSQL = `
SELECT current_cents, withdrawn_cents
FROM balances
WHERE user_id = $1`

	lockBalanceSQL = `
SELECT current_cents
FROM balances
WHERE user_id = $1
FOR UPDATE`

	selectWithdrawalSQL = `
SELECT user_id, sum_cents
FROM withdrawals
WHERE order_number = $1
FOR UPDATE`

	updateBalanceWithdrawSQL = `
UPDATE balances
SET current_cents = current_cents - $2,
    withdrawn_cents = withdrawn_cents + $2
WHERE user_id = $1 AND current_cents >= $2`

	insertWithdrawalSQL = `
INSERT INTO withdrawals (user_id, order_number, sum_cents)
VALUES ($1, $2, $3)`

	selectWithdrawalsSQL = `
SELECT order_number, sum_cents, processed_at
FROM withdrawals
WHERE user_id = $1
ORDER BY processed_at DESC, id DESC`
)

// Balance возвращает остаток баллов и сумму списаний.
func (s *PostgresStorage) Balance(ctx context.Context, userID int64) (model.Balance, error) {
	if err := s.ready(); err != nil {
		return model.Balance{}, err
	}

	var current, withdrawn int64
	err := s.withRetry(ctx, func(ctx context.Context) error {
		err := s.db.QueryRowContext(ctx, selectBalanceSQL, userID).Scan(&current, &withdrawn)
		if errors.Is(err, sql.ErrNoRows) {
			current, withdrawn = 0, 0
			return nil
		}
		return err
	})
	if err != nil {
		s.logger().Error("get balance", zap.Int64("user_id", userID), zap.Error(err))
		return model.Balance{}, err
	}
	return model.Balance{
		Current:   model.FromCents(current),
		Withdrawn: model.FromCents(withdrawn),
	}, nil
}

// Withdraw списывает баллы в счёт указанного заказа.
func (s *PostgresStorage) Withdraw(ctx context.Context, userID int64, order string, sum float64) error {
	if err := s.ready(); err != nil {
		return err
	}
	cents := model.Cents(sum)
	if cents <= 0 {
		return ErrInvalidAmount
	}

	err := s.withRetry(ctx, func(ctx context.Context) error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var current int64
		err = tx.QueryRowContext(ctx, lockBalanceSQL, userID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInsufficientFunds
		}
		if err != nil {
			return err
		}

		var ownerID, taken int64
		err = tx.QueryRowContext(ctx, selectWithdrawalSQL, order).Scan(&ownerID, &taken)
		switch {
		case err == nil:
			if ownerID == userID && taken == cents {
				return nil
			}
			return ErrOrderUsed
		case errors.Is(err, sql.ErrNoRows):
		default:
			return err
		}

		if current < cents {
			return ErrInsufficientFunds
		}
		result, err := tx.ExecContext(ctx, updateBalanceWithdrawSQL, userID, cents)
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrInsufficientFunds
		}
		if _, err = tx.ExecContext(ctx, insertWithdrawalSQL, userID, order, cents); err != nil {
			if isUnique(err) {
				return sameWithdrawal(ctx, tx, userID, order, cents)
			}
			return err
		}
		return tx.Commit()
	})
	if err != nil && !errors.Is(err, ErrInsufficientFunds) && !errors.Is(err, ErrOrderUsed) && !errors.Is(err, ErrInvalidAmount) {
		s.logger().Error("withdraw", zap.Int64("user_id", userID), zap.String("order", order), zap.Error(err))
	}
	return err
}

func sameWithdrawal(ctx context.Context, tx *sql.Tx, userID int64, order string, cents int64) error {
	var ownerID, taken int64
	err := tx.QueryRowContext(ctx, selectWithdrawalSQL, order).Scan(&ownerID, &taken)
	if err != nil {
		return err
	}
	if ownerID == userID && taken == cents {
		return nil
	}
	return ErrOrderUsed
}

// Withdrawals возвращает списания пользователя от новых к старым.
func (s *PostgresStorage) Withdrawals(ctx context.Context, userID int64) ([]model.Withdrawal, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}

	var items []model.Withdrawal
	err := s.withRetry(ctx, func(ctx context.Context) error {
		rows, err := s.db.QueryContext(ctx, selectWithdrawalsSQL, userID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		list := make([]model.Withdrawal, 0)
		for rows.Next() {
			var (
				item      model.Withdrawal
				cents     int64
				processed time.Time
			)
			if err := rows.Scan(&item.Order, &cents, &processed); err != nil {
				return err
			}
			item.UserID = userID
			item.Sum = model.FromCents(cents)
			item.ProcessedAt = model.Timestamp{Time: processed}
			list = append(list, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		items = list
		return nil
	})
	if err != nil {
		s.logger().Error("list withdrawals", zap.Int64("user_id", userID), zap.Error(err))
		return nil, err
	}
	if items == nil {
		items = []model.Withdrawal{}
	}
	return items, nil
}
