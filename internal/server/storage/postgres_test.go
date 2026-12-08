package storage

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"go.uber.org/zap"

	"go-loyalty-program/internal/model"
)

func newMock(t *testing.T) (sqlmock.Sqlmock, *PostgresStorage) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		mock.ExpectClose()
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("sql: %v", err)
		}
	})
	return mock, &PostgresStorage{db: db, log: zap.NewNop()}
}

func TestMigrateAndNewPostgresNil(t *testing.T) {
	if err := migrate(nil); err == nil {
		t.Fatal("nil db must fail migrate")
	}
	if _, err := NewPostgres(nil, nil); err == nil {
		t.Fatal("nil db must fail constructor")
	}
}

func TestOrderConflictError(t *testing.T) {
	err := &OrderConflict{Order: model.Order{UserID: 4, Number: "1"}}
	if err.Error() == "" || !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

func TestPostgresNotReady(t *testing.T) {
	var store *PostgresStorage
	ctx := context.Background()
	checks := []error{
		func() error { _, err := store.Register(ctx, "a", "b"); return err }(),
		func() error { _, err := store.UserByLogin(ctx, "a"); return err }(),
		store.AddOrder(ctx, 1, "1"),
		func() error { _, err := store.Orders(ctx, 1); return err }(),
		func() error { _, err := store.Balance(ctx, 1); return err }(),
		store.Withdraw(ctx, 1, "1", 1),
		func() error { _, err := store.Withdrawals(ctx, 1); return err }(),
		func() error { _, err := store.PendingOrders(ctx, 1); return err }(),
		store.ApplyAccrual(ctx, "1", model.StatusProcessed, 1, true),
	}
	for i, err := range checks {
		if err == nil {
			t.Fatalf("check %d: expected error", i)
		}
	}
	if store.logger() == nil {
		t.Fatal("nil logger")
	}
}

func TestRegisterAndLogin(t *testing.T) {
	mock, store := newMock(t)
	mock.ExpectBegin()
	mock.ExpectQuery(insertUserSQL).WithArgs("alice", "hash").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(7)))
	mock.ExpectExec(insertBalanceSQL).WithArgs(int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	id, err := store.Register(context.Background(), "alice", "hash")
	if err != nil || id != 7 {
		t.Fatalf("id = %d, err = %v", id, err)
	}

	mock.ExpectQuery(selectUserSQL).WithArgs("alice").
		WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash"}).AddRow(int64(7), "alice", "hash"))
	user, err := store.UserByLogin(context.Background(), "alice")
	if err != nil || user.ID != 7 || user.Login != "alice" {
		t.Fatalf("user = %+v, err = %v", user, err)
	}
}

func TestRegisterConflictAndLoginMiss(t *testing.T) {
	mock, store := newMock(t)
	mock.ExpectBegin()
	mock.ExpectQuery(insertUserSQL).WithArgs("alice", "hash").
		WillReturnError(&pgconn.PgError{Code: pgerrcode.UniqueViolation})
	mock.ExpectRollback()
	if _, err := store.Register(context.Background(), "alice", "hash"); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v", err)
	}

	mock.ExpectQuery(selectUserSQL).WithArgs("missing").WillReturnError(sql.ErrNoRows)
	if _, err := store.UserByLogin(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestRegisterBeginError(t *testing.T) {
	mock, store := newMock(t)
	mock.ExpectBegin().WillReturnError(errors.New("down"))
	if _, err := store.Register(context.Background(), "alice", "hash"); err == nil {
		t.Fatal("expected error")
	}
}

func TestAddOrderAndList(t *testing.T) {
	mock, store := newMock(t)
	number := "79927398713"
	uploaded := time.Date(2020, 12, 10, 15, 15, 45, 0, time.UTC)

	mock.ExpectExec(insertOrderSQL).WithArgs(number, int64(7), model.StatusNew).
		WillReturnResult(sqlmock.NewResult(1, 1))
	if err := store.AddOrder(context.Background(), 7, number); err != nil {
		t.Fatal(err)
	}

	mock.ExpectExec(insertOrderSQL).WithArgs(number, int64(8), model.StatusNew).
		WillReturnError(&pgconn.PgError{Code: pgerrcode.UniqueViolation})
	mock.ExpectQuery(selectOrderByNumberSQL).WithArgs(number).
		WillReturnRows(sqlmock.NewRows([]string{"number", "user_id", "status", "accrual_cents", "uploaded_at"}).
			AddRow(number, int64(7), model.StatusNew, nil, uploaded))
	err := store.AddOrder(context.Background(), 8, number)
	var conflict *OrderConflict
	if !errors.As(err, &conflict) || conflict.Order.UserID != 7 {
		t.Fatalf("err = %v", err)
	}

	mock.ExpectQuery(selectOrdersByUserSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"number", "user_id", "status", "accrual_cents", "uploaded_at"}).
			AddRow(number, int64(7), model.StatusProcessed, int64(50050), uploaded))
	orders, err := store.Orders(context.Background(), 7)
	if err != nil || len(orders) != 1 || orders[0].Accrual == nil || *orders[0].Accrual != 500.5 {
		t.Fatalf("orders = %+v, err = %v", orders, err)
	}

	mock.ExpectQuery(selectOrdersByUserSQL).WithArgs(int64(9)).
		WillReturnRows(sqlmock.NewRows([]string{"number", "user_id", "status", "accrual_cents", "uploaded_at"}))
	orders, err = store.Orders(context.Background(), 9)
	if err != nil || len(orders) != 0 {
		t.Fatalf("orders = %+v, err = %v", orders, err)
	}

	mock.ExpectQuery(selectPendingOrdersSQL).WithArgs(10).
		WillReturnRows(sqlmock.NewRows([]string{"number", "user_id", "status", "accrual_cents", "uploaded_at"}).
			AddRow(number, int64(7), model.StatusNew, nil, uploaded))
	pending, err := store.PendingOrders(context.Background(), 0)
	if err != nil || len(pending) != 1 || pending[0].Number != number {
		t.Fatalf("pending = %+v, err = %v", pending, err)
	}
}

func TestOrdersQueryError(t *testing.T) {
	mock, store := newMock(t)
	mock.ExpectQuery(selectOrdersByUserSQL).WithArgs(int64(1)).WillReturnError(errors.New("down"))
	if _, err := store.Orders(context.Background(), 1); err == nil {
		t.Fatal("expected error")
	}
	mock.ExpectQuery(selectPendingOrdersSQL).WithArgs(2).WillReturnError(errors.New("down"))
	if _, err := store.PendingOrders(context.Background(), 2); err == nil {
		t.Fatal("expected error")
	}
}

func TestApplyAccrual(t *testing.T) {
	mock, store := newMock(t)
	number := "79927398713"

	mock.ExpectBegin()
	mock.ExpectQuery(updateOrderProcessingSQL).WithArgs(number).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(int64(7)))
	mock.ExpectCommit()
	if err := store.ApplyAccrual(context.Background(), number, model.StatusProcessing, 0, false); err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(updateOrderInvalidSQL).WithArgs(number).WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	if err := store.ApplyAccrual(context.Background(), number, model.StatusInvalid, 0, false); err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(updateOrderProcessedSQL).WithArgs(number, int64(50050)).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(int64(7)))
	mock.ExpectExec(creditBalanceSQL).WithArgs(int64(7), int64(50050)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := store.ApplyAccrual(context.Background(), number, model.StatusProcessed, 500.5, true); err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(updateOrderProcessedSQL).WithArgs(number, nil).
		WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(int64(7)))
	mock.ExpectCommit()
	if err := store.ApplyAccrual(context.Background(), number, model.StatusProcessed, -3, false); err != nil {
		t.Fatal(err)
	}

	if err := store.ApplyAccrual(context.Background(), number, "NOPE", 1, true); err == nil {
		t.Fatal("unsupported status must fail")
	}
}

func TestBalanceAndWithdraw(t *testing.T) {
	mock, store := newMock(t)
	order := "2377225624"

	mock.ExpectQuery(selectBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents", "withdrawn_cents"}).AddRow(int64(50050), int64(0)))
	balance, err := store.Balance(context.Background(), 7)
	if err != nil || balance.Current != 500.5 || balance.Withdrawn != 0 {
		t.Fatalf("balance = %+v, err = %v", balance, err)
	}

	mock.ExpectQuery(selectBalanceSQL).WithArgs(int64(8)).WillReturnError(sql.ErrNoRows)
	balance, err = store.Balance(context.Background(), 8)
	if err != nil || balance.Current != 0 || balance.Withdrawn != 0 {
		t.Fatalf("empty balance = %+v, err = %v", balance, err)
	}

	if err := store.Withdraw(context.Background(), 7, order, 0); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("err = %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	if err := store.Withdraw(context.Background(), 7, order, 10); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents"}).AddRow(int64(1000)))
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	if err := store.Withdraw(context.Background(), 7, order, 751); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents"}).AddRow(int64(80000)))
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(updateBalanceWithdrawSQL).WithArgs(int64(7), int64(75100)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(insertWithdrawalSQL).WithArgs(int64(7), order, int64(75100)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	if err := store.Withdraw(context.Background(), 7, order, 751); err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents"}).AddRow(int64(80000)))
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "sum_cents"}).AddRow(int64(7), int64(75100)))
	mock.ExpectRollback()
	if err := store.Withdraw(context.Background(), 7, order, 751); err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents"}).AddRow(int64(80000)))
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "sum_cents"}).AddRow(int64(9), int64(75100)))
	mock.ExpectRollback()
	if err := store.Withdraw(context.Background(), 7, order, 751); !errors.Is(err, ErrOrderUsed) {
		t.Fatalf("err = %v", err)
	}

	processed := time.Date(2020, 12, 9, 16, 9, 57, 0, time.UTC)
	mock.ExpectQuery(selectWithdrawalsSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"order_number", "sum_cents", "processed_at"}).
			AddRow(order, int64(75100), processed))
	items, err := store.Withdrawals(context.Background(), 7)
	if err != nil || len(items) != 1 || items[0].Sum != 751 || items[0].Order != order {
		t.Fatalf("items = %+v, err = %v", items, err)
	}

	mock.ExpectQuery(selectWithdrawalsSQL).WithArgs(int64(3)).
		WillReturnRows(sqlmock.NewRows([]string{"order_number", "sum_cents", "processed_at"}))
	items, err = store.Withdrawals(context.Background(), 3)
	if err != nil || len(items) != 0 {
		t.Fatalf("items = %+v, err = %v", items, err)
	}
}

func TestWithdrawUpdateMissAndUniqueReplay(t *testing.T) {
	mock, store := newMock(t)
	order := "2377225624"

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents"}).AddRow(int64(80000)))
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(updateBalanceWithdrawSQL).WithArgs(int64(7), int64(100)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	if err := store.Withdraw(context.Background(), 7, order, 1); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectQuery(lockBalanceSQL).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"current_cents"}).AddRow(int64(80000)))
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(updateBalanceWithdrawSQL).WithArgs(int64(7), int64(100)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(insertWithdrawalSQL).WithArgs(int64(7), order, int64(100)).
		WillReturnError(&pgconn.PgError{Code: pgerrcode.UniqueViolation})
	mock.ExpectQuery(selectWithdrawalSQL).WithArgs(order).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "sum_cents"}).AddRow(int64(7), int64(100)))
	mock.ExpectRollback()
	if err := store.Withdraw(context.Background(), 7, order, 1); err != nil {
		t.Fatal(err)
	}
}
