package accrual

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

type stubStore struct {
	mu      sync.Mutex
	pending []model.Order
	applied []applied
	err     error
	fail    map[string]error
}

type applied struct {
	number     string
	status     string
	accrual    float64
	hasAccrual bool
}

func (s *stubStore) PendingOrders(context.Context, int) ([]model.Order, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.pending, nil
}

func (s *stubStore) ApplyAccrual(_ context.Context, number, status string, accrual float64, hasAccrual bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail[number]; err != nil {
		return err
	}
	s.applied = append(s.applied, applied{number, status, accrual, hasAccrual})
	return nil
}

func (s *stubStore) appliedCopy() []applied {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]applied, len(s.applied))
	copy(out, s.applied)
	return out
}

type stubClient struct {
	mu    sync.Mutex
	calls []string
	fn    func(number string) (Order, error)
}

func (s *stubClient) GetOrder(_ context.Context, number string) (Order, error) {
	s.mu.Lock()
	s.calls = append(s.calls, number)
	s.mu.Unlock()
	return s.fn(number)
}

func (s *stubClient) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func TestWorkerAppliesStatuses(t *testing.T) {
	store := &stubStore{pending: []model.Order{
		{Number: "new"},
		{Number: "done"},
		{Number: "bad"},
		{Number: "wait"},
		{Number: "odd"},
		{Number: "neg"},
	}}
	client := &stubClient{fn: func(number string) (Order, error) {
		switch number {
		case "new":
			return Order{}, ErrNotRegistered
		case "done":
			return Order{Status: StatusProcessed, Accrual: 10, HasAccrual: true}, nil
		case "bad":
			return Order{Status: StatusInvalid}, nil
		case "wait":
			return Order{Status: StatusRegistered}, nil
		case "odd":
			return Order{Status: "UNKNOWN"}, nil
		case "neg":
			return Order{Status: StatusProcessed, Accrual: -1, HasAccrual: true}, nil
		default:
			return Order{}, errors.New("down")
		}
	}}
	worker := NewWorker(nil, store, client, time.Millisecond)
	worker.process(context.Background())

	if client.callCount() != 6 {
		t.Fatalf("calls = %v", client.calls)
	}
	want := map[string]string{
		"done": model.StatusProcessed,
		"bad":  model.StatusInvalid,
		"wait": model.StatusProcessing,
		"neg":  model.StatusProcessed,
	}
	applied := store.appliedCopy()
	if len(applied) != len(want) {
		t.Fatalf("applied = %+v", applied)
	}
	for _, item := range applied {
		if want[item.number] != item.status {
			t.Fatalf("status %s = %s", item.number, item.status)
		}
		if item.number == "neg" && item.accrual != 0 {
			t.Fatalf("negative accrual stored as %v", item.accrual)
		}
	}
}

func TestWorkerStopsOnRateLimit(t *testing.T) {
	pending := make([]model.Order, DefaultBatch*3)
	for i := range pending {
		pending[i].Number = strconv.Itoa(i)
	}
	store := &stubStore{pending: pending}
	client := &stubClient{fn: func(string) (Order, error) {
		return Order{}, &RateLimitError{RetryAfter: time.Millisecond}
	}}
	worker := NewWorker(zap.NewNop(), store, client, 0)
	if worker.interval != DefaultInterval || worker.parallel != DefaultParallel {
		t.Fatalf("interval = %s, parallel = %d", worker.interval, worker.parallel)
	}
	worker.process(context.Background())
	if got := client.callCount(); got == 0 || got > worker.parallel {
		t.Fatalf("calls = %d, parallel = %d", got, worker.parallel)
	}
}

func TestWorkerContinuesAfterErrors(t *testing.T) {
	store := &stubStore{
		pending: []model.Order{{Number: "fail"}, {Number: "ok"}},
		fail:    map[string]error{"ok": errors.New("db")},
	}
	client := &stubClient{fn: func(number string) (Order, error) {
		if number == "fail" {
			return Order{}, errors.New("timeout")
		}
		return Order{Status: StatusProcessing}, nil
	}}
	worker := NewWorker(zap.NewNop(), store, client, time.Millisecond)
	worker.process(context.Background())
	if client.callCount() != 2 || len(store.appliedCopy()) != 0 {
		t.Fatalf("calls = %v, applied = %+v", client.calls, store.appliedCopy())
	}
}

func TestWorkerRetriesServerError(t *testing.T) {
	store := &stubStore{pending: []model.Order{{Number: "1"}}}
	var attempts int
	client := &stubClient{fn: func(string) (Order, error) {
		attempts++
		if attempts == 1 {
			return Order{}, &ServerError{Status: 502}
		}
		return Order{Status: StatusProcessed, Accrual: 3, HasAccrual: true}, nil
	}}
	worker := NewWorker(zap.NewNop(), store, client, time.Millisecond)
	worker.process(context.Background())
	applied := store.appliedCopy()
	if attempts != 2 || len(applied) != 1 || applied[0].status != model.StatusProcessed || applied[0].accrual != 3 {
		t.Fatalf("attempts = %d, applied = %+v", attempts, applied)
	}
}

func TestWorkerPendingErrorAndCancel(t *testing.T) {
	store := &stubStore{err: errors.New("db")}
	client := &stubClient{fn: func(string) (Order, error) { return Order{}, nil }}
	worker := NewWorker(zap.NewNop(), store, client, time.Millisecond)
	worker.process(context.Background())
	if len(client.calls) != 0 {
		t.Fatal("client was called")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	worker.process(ctx)
	if err := worker.wait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait err = %v", err)
	}
	if err := worker.wait(context.Background(), 0); err != nil {
		t.Fatal(err)
	}

	NewWorker(nil, nil, nil, 0).Run(context.Background())
}

func TestWorkerRunStops(t *testing.T) {
	store := &stubStore{}
	client := &stubClient{fn: func(string) (Order, error) { return Order{}, ErrNotRegistered }}
	worker := NewWorker(zap.NewNop(), store, client, 20*time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		worker.Run(ctx)
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}
