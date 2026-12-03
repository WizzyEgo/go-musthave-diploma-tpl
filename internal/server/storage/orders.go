package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

const (
	insertOrderSQL = `
INSERT INTO orders (number, user_id, status)
VALUES ($1, $2, $3)`

	selectOrderByNumberSQL = `
SELECT number, user_id, status, accrual_cents, uploaded_at
FROM orders
WHERE number = $1`

	selectOrdersByUserSQL = `
SELECT number, user_id, status, accrual_cents, uploaded_at
FROM orders
WHERE user_id = $1
ORDER BY uploaded_at DESC, id DESC`

	selectPendingOrdersSQL = `
SELECT number, user_id, status, accrual_cents, uploaded_at
FROM orders
WHERE status IN ('NEW', 'PROCESSING')
ORDER BY uploaded_at, id
LIMIT $1`

	updateOrderProcessingSQL = `
UPDATE orders
SET status = 'PROCESSING'
WHERE number = $1 AND status = 'NEW'
RETURNING user_id`

	updateOrderInvalidSQL = `
UPDATE orders
SET status = 'INVALID', accrual_cents = NULL
WHERE number = $1 AND status IN ('NEW', 'PROCESSING')
RETURNING user_id`

	updateOrderProcessedSQL = `
UPDATE orders
SET status = 'PROCESSED', accrual_cents = $2
WHERE number = $1 AND status IN ('NEW', 'PROCESSING')
RETURNING user_id`

	creditBalanceSQL = `
INSERT INTO balances (user_id, current_cents, withdrawn_cents)
VALUES ($1, $2, 0)
ON CONFLICT (user_id) DO UPDATE
SET current_cents = balances.current_cents + EXCLUDED.current_cents`
)

type scanner interface {
	Scan(dest ...any) error
}

func scanOrder(row scanner) (model.Order, error) {
	var (
		order    model.Order
		cents    sql.NullInt64
		uploaded time.Time
	)
	if err := row.Scan(&order.Number, &order.UserID, &order.Status, &cents, &uploaded); err != nil {
		return model.Order{}, err
	}
	order.UploadedAt = model.Timestamp{Time: uploaded}
	if cents.Valid {
		value := model.FromCents(cents.Int64)
		order.Accrual = &value
	}
	return order, nil
}

// AddOrder сохраняет номер заказа со статусом NEW.
func (s *PostgresStorage) AddOrder(ctx context.Context, userID int64, number string) error {
	if err := s.ready(); err != nil {
		return err
	}

	err := s.withRetry(ctx, func(ctx context.Context) error {
		_, err := s.db.ExecContext(ctx, insertOrderSQL, number, userID, model.StatusNew)
		if err == nil || !isUnique(err) {
			return err
		}
		order, ferr := scanOrder(s.db.QueryRowContext(ctx, selectOrderByNumberSQL, number))
		if ferr != nil {
			return ferr
		}
		return &OrderConflict{Order: order}
	})
	if err != nil {
		var conflict *OrderConflict
		if !errors.As(err, &conflict) {
			s.logger().Error("add order", zap.String("number", number), zap.Error(err))
		}
	}
	return err
}

// Orders возвращает заказы пользователя от новых к старым.
func (s *PostgresStorage) Orders(ctx context.Context, userID int64) ([]model.Order, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}

	var orders []model.Order
	err := s.withRetry(ctx, func(ctx context.Context) error {
		rows, err := s.db.QueryContext(ctx, selectOrdersByUserSQL, userID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		list, err := collectOrders(rows)
		if err != nil {
			return err
		}
		orders = list
		return nil
	})
	if err != nil {
		s.logger().Error("list orders", zap.Int64("user_id", userID), zap.Error(err))
		return nil, err
	}
	if orders == nil {
		orders = []model.Order{}
	}
	return orders, nil
}

// PendingOrders возвращает заказы, по которым расчёт ещё не завершён.
func (s *PostgresStorage) PendingOrders(ctx context.Context, limit int) ([]model.Order, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}

	var orders []model.Order
	err := s.withRetry(ctx, func(ctx context.Context) error {
		rows, err := s.db.QueryContext(ctx, selectPendingOrdersSQL, limit)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		list, err := collectOrders(rows)
		if err != nil {
			return err
		}
		orders = list
		return nil
	})
	if err != nil {
		s.logger().Error("list pending orders", zap.Error(err))
		return nil, err
	}
	if orders == nil {
		orders = []model.Order{}
	}
	return orders, nil
}

func collectOrders(rows *sql.Rows) ([]model.Order, error) {
	list := make([]model.Order, 0)
	for rows.Next() {
		order, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, order)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// ApplyAccrual обновляет статус заказа и один раз зачисляет баллы на счёт.
func (s *PostgresStorage) ApplyAccrual(ctx context.Context, number, status string, accrual float64, hasAccrual bool) error {
	if err := s.ready(); err != nil {
		return err
	}
	switch status {
	case model.StatusProcessing, model.StatusInvalid, model.StatusProcessed:
	default:
		return fmt.Errorf("unsupported status %q", status)
	}
	if accrual < 0 {
		accrual = 0
	}

	var accrualValue any
	cents := model.Cents(accrual)
	if status == model.StatusProcessed && hasAccrual {
		accrualValue = cents
	}

	err := s.withRetry(ctx, func(ctx context.Context) error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()

		var userID int64
		switch status {
		case model.StatusProcessing:
			err = tx.QueryRowContext(ctx, updateOrderProcessingSQL, number).Scan(&userID)
		case model.StatusInvalid:
			err = tx.QueryRowContext(ctx, updateOrderInvalidSQL, number).Scan(&userID)
		default:
			err = tx.QueryRowContext(ctx, updateOrderProcessedSQL, number, accrualValue).Scan(&userID)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status == model.StatusProcessed && hasAccrual && cents > 0 {
			if _, err = tx.ExecContext(ctx, creditBalanceSQL, userID, cents); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if err != nil {
		s.logger().Error("apply accrual", zap.String("number", number), zap.String("status", status), zap.Error(err))
	}
	return err
}
