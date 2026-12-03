package storage

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
	"go-loyalty-program/internal/server/database"
)

func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("DATABASE_URI")
	if dsn == "" {
		t.Skip("DATABASE_URI is not set")
	}

	client, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	store, err := NewPostgres(client.DB(), zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}

	login := "it-" + time.Now().UTC().Format("20060102150405.000000000")
	userID, err := store.Register(ctx, login, "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(ctx, login, "hash"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate register err = %v", err)
	}
	user, err := store.UserByLogin(ctx, login)
	if err != nil || user.ID != userID {
		t.Fatalf("user = %+v, err = %v", user, err)
	}

	const (
		first  = "79927398713"
		second = "12345678903"
		spend  = "2377225624"
	)
	if err := store.AddOrder(ctx, userID, first); err != nil {
		t.Fatal(err)
	}
	err = store.AddOrder(ctx, userID, first)
	var conflict *OrderConflict
	if !errors.As(err, &conflict) || conflict.Order.UserID != userID {
		t.Fatalf("same user conflict = %v", err)
	}

	otherID, err := store.Register(ctx, login+"-b", "hash")
	if err != nil {
		t.Fatal(err)
	}
	err = store.AddOrder(ctx, otherID, first)
	if !errors.As(err, &conflict) || conflict.Order.UserID != userID {
		t.Fatalf("other user conflict = %v", err)
	}
	if err := store.AddOrder(ctx, userID, second); err != nil {
		t.Fatal(err)
	}

	pending, err := store.PendingOrders(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !containsNumber(pending, first) || !containsNumber(pending, second) {
		t.Fatalf("pending = %+v", pending)
	}

	if err := store.ApplyAccrual(ctx, first, model.StatusProcessing, 0, false); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyAccrual(ctx, first, model.StatusProcessed, 500.5, true); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyAccrual(ctx, first, model.StatusProcessed, 500.5, true); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyAccrual(ctx, second, model.StatusInvalid, 0, false); err != nil {
		t.Fatal(err)
	}

	orders, err := store.Orders(ctx, userID)
	if err != nil || len(orders) != 2 {
		t.Fatalf("orders = %+v, err = %v", orders, err)
	}
	if orders[0].Number != second || orders[1].Number != first {
		t.Fatalf("order sort = %s, %s", orders[0].Number, orders[1].Number)
	}
	if orders[1].Status != model.StatusProcessed || orders[1].Accrual == nil || *orders[1].Accrual != 500.5 {
		t.Fatalf("processed = %+v", orders[1])
	}
	if orders[0].Status != model.StatusInvalid {
		t.Fatalf("invalid = %+v", orders[0])
	}

	balance, err := store.Balance(ctx, userID)
	if err != nil || balance.Current != 500.5 || balance.Withdrawn != 0 {
		t.Fatalf("balance = %+v, err = %v", balance, err)
	}
	if err := store.Withdraw(ctx, userID, spend, 600); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}
	if err := store.Withdraw(ctx, userID, spend, 42); err != nil {
		t.Fatal(err)
	}
	if err := store.Withdraw(ctx, userID, spend, 42); err != nil {
		t.Fatal(err)
	}
	if err := store.Withdraw(ctx, userID, spend, 10); !errors.Is(err, ErrOrderUsed) {
		t.Fatalf("err = %v", err)
	}

	balance, err = store.Balance(ctx, userID)
	if err != nil || balance.Current != 458.5 || balance.Withdrawn != 42 {
		t.Fatalf("balance after withdraw = %+v, err = %v", balance, err)
	}
	items, err := store.Withdrawals(ctx, userID)
	if err != nil || len(items) != 1 || items[0].Order != spend || items[0].Sum != 42 {
		t.Fatalf("withdrawals = %+v, err = %v", items, err)
	}
	empty, err := store.Withdrawals(ctx, otherID)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty = %+v, err = %v", empty, err)
	}
}

func containsNumber(orders []model.Order, number string) bool {
	for _, order := range orders {
		if order.Number == number {
			return true
		}
	}
	return false
}
