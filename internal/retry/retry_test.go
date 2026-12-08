package retry

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDoRetriesOnlyRetriableErrors(t *testing.T) {
	backoff := []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}

	t.Run("success", func(t *testing.T) {
		calls := 0
		err := do(context.Background(), backoff, func() error {
			calls++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatalf("calls = %d", calls)
		}
	})

	t.Run("permanent", func(t *testing.T) {
		calls := 0
		permanent := errors.New("permanent")
		err := do(context.Background(), backoff, func() error {
			calls++
			return permanent
		})
		if !errors.Is(err, permanent) || calls != 1 {
			t.Fatalf("err = %v, calls = %d", err, calls)
		}
	})

	t.Run("three extra attempts", func(t *testing.T) {
		calls := 0
		temporary := errors.New("temporary")
		err := do(context.Background(), backoff, func() error {
			calls++
			return Retriable(temporary)
		})
		if !errors.Is(err, temporary) || calls != len(backoff)+1 {
			t.Fatalf("err = %v, calls = %d", err, calls)
		}
	})

	t.Run("recovers", func(t *testing.T) {
		calls := 0
		err := do(context.Background(), backoff, func() error {
			calls++
			if calls < 3 {
				return Retriable(errors.New("temporary"))
			}
			return nil
		})
		if err != nil || calls != 3 {
			t.Fatalf("err = %v, calls = %d", err, calls)
		}
	})
}

func TestDoStopsWhenContextCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := do(ctx, []time.Duration{time.Hour}, func() error {
		calls++
		cancel()
		return Retriable(errors.New("temporary"))
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

func TestRetriableNil(t *testing.T) {
	if Retriable(nil) != nil {
		t.Fatal("nil error must stay nil")
	}
	var wrapped *retriableError
	if wrapped.Error() == "" {
		t.Fatal("nil retriable error string is empty")
	}
	if wrapped.Unwrap() != nil {
		t.Fatal("nil unwrap")
	}
}

func TestDefaultBackoff(t *testing.T) {
	want := []time.Duration{time.Second, 3 * time.Second, 5 * time.Second}
	got := backoffDelays()
	if len(got) != len(want) {
		t.Fatalf("len = %d", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("backoff[%d] = %s", i, got[i])
		}
	}
}

func TestDoUsesDefaultBackoff(t *testing.T) {
	err := Do(context.Background(), func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
}
