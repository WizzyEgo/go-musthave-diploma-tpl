// Package storage хранит пользователей, заказы, баланс и списания в PostgreSQL.
package storage

import (
	"context"

	"go-loyalty-program/internal/model"
)

// Storage — операции накопительной системы лояльности.
// Суммы в аргументах и результатах заданы в баллах, не в центах.
type Storage interface {
	// Register создаёт пользователя и нулевой баланс. Повтор логина — ErrConflict.
	Register(ctx context.Context, login, passwordHash string) (int64, error)
	// UserByLogin возвращает пользователя или ErrNotFound.
	UserByLogin(ctx context.Context, login string) (model.User, error)
	// AddOrder сохраняет новый номер. Если номер уже есть, возвращает *OrderConflict.
	AddOrder(ctx context.Context, userID int64, number string) error
	// Orders возвращает заказы пользователя от новых к старым.
	Orders(ctx context.Context, userID int64) ([]model.Order, error)
	// Balance возвращает остаток и сумму списаний. Для неизвестного пользователя — нули.
	Balance(ctx context.Context, userID int64) (model.Balance, error)
	// Withdraw списывает баллы. ErrInsufficientFunds — не хватает средств,
	// ErrOrderUsed — номер уже использован с другой суммой или другим пользователем.
	// Повтор того же списания тем же пользователем завершается без ошибки и без второго списания.
	Withdraw(ctx context.Context, userID int64, order string, sum float64) error
	// Withdrawals возвращает списания пользователя от новых к старым.
	Withdrawals(ctx context.Context, userID int64) ([]model.Withdrawal, error)
	// PendingOrders возвращает заказы в статусах NEW и PROCESSING, сначала самые старые.
	PendingOrders(ctx context.Context, limit int) ([]model.Order, error)
	// ApplyAccrual переводит заказ в новый статус. Начисление зачисляется один раз,
	// только при переходе в PROCESSED. Повторный вызов для окончательного статуса ничего не меняет.
	ApplyAccrual(ctx context.Context, number, status string, accrual float64, hasAccrual bool) error
}
