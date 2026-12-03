// Package model описывает пользователей, заказы, баланс и списания системы лояльности.
// Денежные суммы в JSON передаются в баллах (1 балл = 1 единица валюты).
// В базе баллов хранятся целые центы, чтобы не терять дробную часть при сложении.
package model

// Статусы обработки заказа в системе лояльности.
// INVALID и PROCESSED окончательные: повторно такой заказ не рассчитывается.
const (
	// StatusNew — заказ загружен пользователем и ещё не отправлен в систему расчёта.
	StatusNew = "NEW"
	// StatusProcessing — вознаграждение по заказу рассчитывается.
	StatusProcessing = "PROCESSING"
	// StatusInvalid — система расчёта отказала в начислении.
	StatusInvalid = "INVALID"
	// StatusProcessed — расчёт получен и баллы, если они есть, зачислены на счёт.
	StatusProcessed = "PROCESSED"
)

// User — зарегистрированный пользователь системы лояльности.
type User struct {
	ID           int64
	Login        string
	PasswordHash string
}

// Order — номер заказа, загруженный пользователем для расчёта баллов.
// В JSON попадают только поля, которые отдаёт GET /api/user/orders.
type Order struct {
	Number     string    `json:"number"`
	UserID     int64     `json:"-"`
	Status     string    `json:"status"`
	Accrual    *float64  `json:"accrual,omitempty"`
	UploadedAt Timestamp `json:"uploaded_at"`
}

// Balance — текущий остаток баллов и сумма всех списаний пользователя.
type Balance struct {
	Current   float64 `json:"current"`
	Withdrawn float64 `json:"withdrawn"`
}

// Withdrawal — факт списания баллов в счёт оплаты заказа.
type Withdrawal struct {
	Order       string    `json:"order"`
	Sum         float64   `json:"sum"`
	ProcessedAt Timestamp `json:"processed_at"`
	UserID      int64     `json:"-"`
}

// PublicOrder скрывает начисление, если расчёт ещё не завершён или баллов нет.
// Поле accrual в ответе есть только у обработанного заказа с положительным начислением.
func PublicOrder(order Order) Order {
	if order.Status != StatusProcessed || order.Accrual == nil || *order.Accrual <= 0 {
		order.Accrual = nil
	}
	return order
}
