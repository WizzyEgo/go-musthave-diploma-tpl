package accrual

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

const (
	// DefaultInterval — пауза между циклами опроса системы расчёта.
	DefaultInterval = time.Second
	// DefaultBatch — сколько необработанных заказов берётся за один цикл.
	DefaultBatch = 10
)

// Store — часть хранилища, которая нужна фоновому расчёту начислений.
type Store interface {
	PendingOrders(ctx context.Context, limit int) ([]model.Order, error)
	ApplyAccrual(ctx context.Context, number, status string, accrual float64, hasAccrual bool) error
}

// OrderClient запрашивает расчёт одного заказа.
type OrderClient interface {
	GetOrder(ctx context.Context, number string) (Order, error)
}

// Worker периодически забирает заказы в статусах NEW и PROCESSING
// и обновляет их по ответу системы расчёта.
type Worker struct {
	log      *zap.Logger
	store    Store
	client   OrderClient
	interval time.Duration
	batch    int
}

// NewWorker собирает воркер. Пустой интервал заменяется на DefaultInterval.
func NewWorker(log *zap.Logger, store Store, client OrderClient, interval time.Duration) *Worker {
	if log == nil {
		log = zap.NewNop()
	}
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Worker{
		log:      log,
		store:    store,
		client:   client,
		interval: interval,
		batch:    DefaultBatch,
	}
}

// Run обрабатывает очередь сразу и далее по таймеру, пока не отменён ctx.
func (w *Worker) Run(ctx context.Context) {
	if w == nil || w.store == nil || w.client == nil {
		return
	}
	w.process(ctx)

	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.process(ctx)
		}
	}
}

func (w *Worker) process(ctx context.Context) {
	if err := ctx.Err(); err != nil {
		return
	}
	orders, err := w.store.PendingOrders(ctx, w.batch)
	if err != nil {
		w.log.Error("list pending orders", zap.Error(err))
		return
	}

	for _, order := range orders {
		if err := ctx.Err(); err != nil {
			return
		}
		result, err := w.client.GetOrder(ctx, order.Number)
		if err != nil {
			var limit *RateLimitError
			if errors.As(err, &limit) {
				w.log.Warn("accrual rate limit", zap.Duration("retry_after", limit.RetryAfter))
				_ = w.wait(ctx, limit.RetryAfter)
				return
			}
			if errors.Is(err, ErrNotRegistered) {
				continue
			}
			w.log.Error("accrual request failed", zap.String("order", order.Number), zap.Error(err))
			continue
		}
		if err := w.apply(ctx, order.Number, result); err != nil {
			w.log.Error("apply accrual", zap.String("order", order.Number), zap.Error(err))
		}
	}
}

func (w *Worker) apply(ctx context.Context, number string, result Order) error {
	switch result.Status {
	case StatusRegistered, StatusProcessing:
		return w.store.ApplyAccrual(ctx, number, model.StatusProcessing, 0, false)
	case StatusInvalid:
		return w.store.ApplyAccrual(ctx, number, model.StatusInvalid, 0, false)
	case StatusProcessed:
		accrual := result.Accrual
		if accrual < 0 {
			w.log.Warn("negative accrual is ignored", zap.String("order", number), zap.Float64("accrual", accrual))
			accrual = 0
		}
		err := w.store.ApplyAccrual(ctx, number, model.StatusProcessed, accrual, result.HasAccrual)
		if err == nil {
			w.log.Info("order processed", zap.String("order", number), zap.Float64("accrual", accrual))
		}
		return err
	default:
		w.log.Warn("unknown accrual status", zap.String("order", number), zap.String("status", result.Status))
		return nil
	}
}

func (w *Worker) wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
