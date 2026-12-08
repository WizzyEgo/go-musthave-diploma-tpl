// Package accrual — HTTP-клиент внешней системы расчёта баллов и фоновый опрос заказов.
// Система расчёта считается чёрным ящиком: клиенту доступны только статус и сумма начисления.
package accrual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
)

const clientTimeout = 10 * time.Second

// Статусы ответа системы расчёта начислений.
const (
	// StatusRegistered — заказ зарегистрирован, вознаграждение ещё не посчитано.
	StatusRegistered = "REGISTERED"
	// StatusProcessing — расчёт начисления выполняется.
	StatusProcessing = "PROCESSING"
	// StatusInvalid — заказ не принят к расчёту.
	StatusInvalid = "INVALID"
	// StatusProcessed — расчёт окончен, в Accrual лежит сумма, если она есть.
	StatusProcessed = "PROCESSED"
)

// ErrNotRegistered — заказ ещё не зарегистрирован в системе расчёта (HTTP 204).
var ErrNotRegistered = errors.New("order is not registered in the accrual system")

const defaultRetryAfter = 60 * time.Second

// RateLimitError — система расчёта вернула 429. RetryAfter берётся из заголовка Retry-After.
type RateLimitError struct {
	RetryAfter time.Duration
}

// Error возвращает текст ограничения частоты запросов.
func (e *RateLimitError) Error() string {
	if e == nil {
		return "accrual rate limit"
	}
	return fmt.Sprintf("accrual rate limit, retry after %s", e.RetryAfter)
}

// ServerError — система расчёта ответила 5xx. Такой ответ временный, запрос можно повторить.
type ServerError struct {
	Status int
}

// Error возвращает код ответа системы расчёта.
func (e *ServerError) Error() string {
	if e == nil {
		return "accrual server error"
	}
	return fmt.Sprintf("accrual system status %d", e.Status)
}

// Order — ответ GET /api/orders/{number}.
type Order struct {
	Number     string
	Status     string
	Accrual    float64
	HasAccrual bool
}

// Client ходит в систему расчёта начислений.
type Client struct {
	baseURL string
	http    *http.Client
	log     *zap.Logger
}

// NewClient проверяет адрес системы расчёта. Схема http добавляется, если её нет.
// address — базовый URL без пути /api/orders.
func NewClient(address string, log *zap.Logger) (*Client, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, errors.New("accrual system address is empty")
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid accrual system address %q", address)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	address = strings.TrimRight(parsed.String(), "/")
	if log == nil {
		log = zap.NewNop()
	}
	return &Client{
		baseURL: address,
		http:    &http.Client{Timeout: clientTimeout},
		log:     log,
	}, nil
}

type orderPayload struct {
	Order   string   `json:"order"`
	Status  string   `json:"status"`
	Accrual *float64 `json:"accrual"`
}

// GetOrder запрашивает расчёт по номеру заказа.
func (c *Client) GetOrder(ctx context.Context, number string) (Order, error) {
	if c == nil || c.http == nil {
		return Order{}, errors.New("accrual client is not configured")
	}
	endpoint := c.baseURL + "/api/orders/" + url.PathEscape(number)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Order{}, err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return Order{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	c.log.Debug("accrual response", zap.String("order", number), zap.Int("status", resp.StatusCode))

	switch resp.StatusCode {
	case http.StatusNoContent:
		return Order{}, ErrNotRegistered
	case http.StatusTooManyRequests:
		return Order{}, &RateLimitError{RetryAfter: c.retryAfter(resp.Header.Get("Retry-After"))}
	case http.StatusOK:
		return decodeOrder(resp.Body)
	default:
		if resp.StatusCode >= http.StatusInternalServerError {
			return Order{}, &ServerError{Status: resp.StatusCode}
		}
		return Order{}, fmt.Errorf("accrual system status %d", resp.StatusCode)
	}
}

func decodeOrder(body io.Reader) (Order, error) {
	raw, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return Order{}, err
	}
	var payload orderPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Order{}, err
	}
	if payload.Status == "" {
		return Order{}, errors.New("accrual response has no status")
	}
	order := Order{Number: payload.Order, Status: payload.Status}
	if payload.Accrual != nil {
		order.HasAccrual = true
		order.Accrual = *payload.Accrual
	}
	return order, nil
}

func (c *Client) retryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return defaultRetryAfter
	}
	if seconds, err := strconv.Atoi(header); err == nil {
		if seconds < 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	when, err := http.ParseTime(header)
	if err != nil {
		if c != nil && c.log != nil {
			c.log.Warn("cannot parse Retry-After, using default", zap.String("retry_after", header))
		}
		return defaultRetryAfter
	}
	delay := time.Until(when)
	if delay < 0 {
		return 0
	}
	return delay
}
