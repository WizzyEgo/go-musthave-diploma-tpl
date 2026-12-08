package accrual

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
	"go-loyalty-program/internal/retry"
)

const (
	// DefaultInterval — пауза между циклами опроса системы расчёта.
	DefaultInterval = time.Second
	// DefaultBatch — сколько необработанных заказов берётся за один цикл.
	DefaultBatch = 10
	// DefaultParallel — сколько заказов одного цикла опрашиваются одновременно.
	DefaultParallel = 5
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
	parallel int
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
		parallel: DefaultParallel,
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

// poll — состояние одного цикла опроса. Первый 429 останавливает запуск новых запросов.
type poll struct {
	cancel context.CancelFunc
	stop   atomic.Bool
	mu     sync.Mutex
	limit  *RateLimitError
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

	parallel := w.parallel
	if parallel <= 0 {
		parallel = DefaultParallel
	}
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	state := &poll{cancel: cancel}
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup

launch:
	for _, order := range orders {
		if state.stop.Load() {
			break
		}
		select {
		case <-fetchCtx.Done():
			break launch
		case sem <- struct{}{}:
		}
		if state.stop.Load() || fetchCtx.Err() != nil {
			<-sem
			break
		}

		wg.Add(1)
		number := order.Number
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			w.processOrder(ctx, fetchCtx, state, number)
		}()
	}
	wg.Wait()

	state.mu.Lock()
	limit := state.limit
	state.mu.Unlock()
	if limit != nil {
		w.log.Warn("accrual rate limit", zap.Duration("retry_after", limit.RetryAfter))
		_ = w.wait(ctx, limit.RetryAfter)
	}
}

func (w *Worker) processOrder(ctx, fetchCtx context.Context, state *poll, number string) {
	result, err := w.fetchOrder(fetchCtx, number)
	if err != nil {
		var limit *RateLimitError
		if errors.As(err, &limit) {
			state.mu.Lock()
			if state.limit == nil {
				state.limit = limit
			}
			state.mu.Unlock()
			state.stop.Store(true)
			state.cancel()
			return
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, ErrNotRegistered) {
			return
		}
		w.log.Error("accrual request failed", zap.String("order", number), zap.Error(err))
		return
	}
	if err := w.apply(ctx, number, result); err != nil {
		w.log.Error("apply accrual", zap.String("order", number), zap.Error(err))
	}
}

// fetchOrder повторяет GetOrder, пока система расчёта отвечает 5xx.
func (w *Worker) fetchOrder(ctx context.Context, number string) (Order, error) {
	var result Order
	err := retry.Do(ctx, func() error {
		order, err := w.client.GetOrder(ctx, number)
		if err == nil {
			result = order
			return nil
		}
		var server *ServerError
		if errors.As(err, &server) {
			w.log.Warn("accrual server error, retrying",
				zap.String("order", number),
				zap.Int("status", server.Status),
			)
			return retry.Retriable(err)
		}
		return err
	})
	return result, err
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
