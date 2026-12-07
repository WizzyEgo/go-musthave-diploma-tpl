package accrual

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestNewClient(t *testing.T) {
	client, err := NewClient("accrual.test:8081/", zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if client.baseURL != "http://accrual.test:8081" {
		t.Fatalf("base = %q", client.baseURL)
	}
	if _, err := NewClient("  ", nil); err == nil {
		t.Fatal("empty address must fail")
	}
	if _, err := NewClient("ftp://accrual.test", nil); err == nil {
		t.Fatal("ftp address must fail")
	}
	if _, err := NewClient("http://", nil); err == nil {
		t.Fatal("empty host must fail")
	}
}

func TestGetOrder(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/api/orders/processed":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"order":"processed","status":"PROCESSED","accrual":500.5}`))
		case "/api/orders/plain":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"order":"plain","status":"PROCESSED"}`))
		case "/api/orders/missing":
			w.WriteHeader(http.StatusNoContent)
		case "/api/orders/busy":
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("No more than N requests per minute allowed"))
		case "/api/orders/later":
			w.Header().Set("Retry-After", time.Now().Add(3*time.Second).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusTooManyRequests)
		case "/api/orders/bad-retry":
			w.Header().Set("Retry-After", "soon")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/api/orders/negative-retry":
			w.Header().Set("Retry-After", "-5")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/api/orders/past":
			w.Header().Set("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
			w.WriteHeader(http.StatusTooManyRequests)
		case "/api/orders/broken":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{`))
		case "/api/orders/empty":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"order":"empty"}`))
		case "/api/orders/rejected":
			w.WriteHeader(http.StatusBadRequest)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client, err := NewClient(srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}

	order, err := client.GetOrder(context.Background(), "processed")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/orders/processed" || order.Status != StatusProcessed || !order.HasAccrual || order.Accrual != 500.5 {
		t.Fatalf("order = %+v, path = %s", order, gotPath)
	}

	order, err = client.GetOrder(context.Background(), "plain")
	if err != nil || order.HasAccrual {
		t.Fatalf("order = %+v, err = %v", order, err)
	}
	if _, err := client.GetOrder(context.Background(), "missing"); err != ErrNotRegistered {
		t.Fatalf("err = %v", err)
	}

	_, err = client.GetOrder(context.Background(), "busy")
	var limit *RateLimitError
	if err == nil || !errors.As(err, &limit) || limit.RetryAfter != 2*time.Second {
		t.Fatalf("err = %v", err)
	}
	wrapped := fmt.Errorf("accrual: %w", err)
	if !errors.As(wrapped, &limit) || limit.RetryAfter != 2*time.Second {
		t.Fatalf("wrapped err = %v", wrapped)
	}
	_, err = client.GetOrder(context.Background(), "later")
	if err == nil || !errors.As(err, &limit) || limit.RetryAfter <= 0 {
		t.Fatalf("dated retry err = %v", err)
	}
	_, err = client.GetOrder(context.Background(), "bad-retry")
	if err == nil || !errors.As(err, &limit) || limit.RetryAfter != 60*time.Second {
		t.Fatalf("bad retry err = %v", err)
	}
	_, err = client.GetOrder(context.Background(), "negative-retry")
	if err == nil || !errors.As(err, &limit) || limit.RetryAfter != 0 {
		t.Fatalf("negative retry err = %v", err)
	}
	_, err = client.GetOrder(context.Background(), "past")
	if err == nil || !errors.As(err, &limit) || limit.RetryAfter != 0 {
		t.Fatalf("past retry err = %v", err)
	}
	if _, err := client.GetOrder(context.Background(), "broken"); err == nil {
		t.Fatal("broken json must fail")
	}
	if _, err := client.GetOrder(context.Background(), "empty"); err == nil {
		t.Fatal("empty status must fail")
	}
	_, err = client.GetOrder(context.Background(), "boom")
	var server *ServerError
	if err == nil || !errors.As(err, &server) || server.Status != http.StatusInternalServerError {
		t.Fatalf("500 err = %v", err)
	}
	_, err = client.GetOrder(context.Background(), "rejected")
	if err == nil || errors.As(err, &server) {
		t.Fatalf("400 err = %v", err)
	}

	var nilClient *Client
	if _, err := nilClient.GetOrder(context.Background(), "x"); err == nil {
		t.Fatal("nil client must fail")
	}
	if (&RateLimitError{}).Error() == "" || ((*RateLimitError)(nil)).Error() == "" {
		t.Fatal("empty rate limit error text")
	}
	if (&ServerError{}).Error() == "" || ((*ServerError)(nil)).Error() == "" {
		t.Fatal("empty server error text")
	}
}

func TestRetryAfterWarnsWhenHeaderIsInvalid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "soon")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	core, logs := observer.New(zap.WarnLevel)
	client, err := NewClient(srv.URL, zap.New(core))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetOrder(context.Background(), "1")
	var limit *RateLimitError
	if err == nil || !errors.As(err, &limit) || limit.RetryAfter != defaultRetryAfter {
		t.Fatalf("err = %v", err)
	}
	if logs.FilterMessage("cannot parse Retry-After, using default").Len() != 1 {
		t.Fatalf("logs = %v", logs.All())
	}
}
