package accrual

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

type stubStore struct {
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
	if err := s.fail[number]; err != nil {
		return err
	}
	s.applied = append(s.applied, applied{number, status, accrual, hasAccrual})
	return nil
}

type stubClient struct {
	calls []string
	fn    func(number string) (Order, error)
}

func (s *stubClient) GetOrder(_ context.Context, number string) (Order, error) {
	s.calls = append(s.calls, number)
	return s.fn(number)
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

	if len(client.calls) != 6 {
		t.Fatalf("calls = %v", client.calls)
	}
	want := map[string]string{
		"done": model.StatusProcessed,
		"bad":  model.StatusInvalid,
		"wait": model.StatusProcessing,
		"neg":  model.StatusProcessed,
	}
	if len(store.applied) != len(want) {
		t.Fatalf("applied = %+v", store.applied)
	}
	for _, item := range store.applied {
		if want[item.number] != item.status {
			t.Fatalf("status %s = %s", item.number, item.status)
		}
		if item.number == "neg" && item.accrual != 0 {
			t.Fatalf("negative accrual stored as %v", item.accrual)
		}
	}
}

func TestWorkerStopsOnRateLimit(t *testing.T) {
	store := &stubStore{pending: []model.Order{{Number: "1"}, {Number: "2"}}}
	client := &stubClient{fn: func(string) (Order, error) {
		return Order{}, &RateLimitError{RetryAfter: time.Millisecond}
	}}
	worker := NewWorker(zap.NewNop(), store, client, 0)
	if worker.interval != DefaultInterval {
		t.Fatalf("interval = %s", worker.interval)
	}
	worker.process(context.Background())
	if len(client.calls) != 1 {
		t.Fatalf("calls = %d", len(client.calls))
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
	if len(client.calls) != 2 || len(store.applied) != 0 {
		t.Fatalf("calls = %v, applied = %+v", client.calls, store.applied)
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
