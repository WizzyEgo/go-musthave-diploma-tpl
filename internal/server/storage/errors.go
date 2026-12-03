package storage

import (
	"errors"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"

	"go-loyalty-program/internal/model"
)

var (
	// ErrConflict — логин уже занят.
	ErrConflict = errors.New("conflict")
	// ErrNotFound — пользователь не найден.
	ErrNotFound = errors.New("not found")
	// ErrInsufficientFunds — на счёте меньше баллов, чем запрошено к списанию.
	ErrInsufficientFunds = errors.New("insufficient funds")
	// ErrOrderUsed — номер заказа уже использован для другого списания.
	ErrOrderUsed = errors.New("order already used")
	// ErrInvalidAmount — сумма списания не положительна.
	ErrInvalidAmount = errors.New("invalid amount")
)

// OrderConflict — номер заказа уже загружен. Order содержит текущего владельца.
type OrderConflict struct {
	Order model.Order
}

// Error возвращает текст конфликта номера заказа.
func (e *OrderConflict) Error() string {
	return "order already uploaded"
}

// Unwrap связывает конфликт заказа с ErrConflict.
func (e *OrderConflict) Unwrap() error {
	return ErrConflict
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgerrcode.UniqueViolation
}
