package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"go-loyalty-program/internal/auth"
	"go-loyalty-program/internal/compress"
	"go-loyalty-program/internal/model"
	"go-loyalty-program/internal/server/storage"
)

var _ storage.Storage = (*memStore)(nil)

const (
	validOrder    = "79927398713"
	secondOrder   = "12345678903"
	withdrawOrder = "2377225624"
)

func TestLoyaltyAPI(t *testing.T) {
	store := newMemStore()
	tokens := auth.NewManager(time.Hour, bcrypt.MinCost)
	router := NewRouter(zap.NewNop(), store, tokens)

	tokenA := register(t, router, "alice", "secret")
	tokenB := register(t, router, "bob", "secret")
	if status, _ := call(router, http.MethodPost, "/api/user/register", `{"login":"alice","password":"secret"}`, ""); status != http.StatusConflict {
		t.Fatalf("duplicate status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/login", `{"login":"alice","password":"nope"}`, ""); status != http.StatusUnauthorized {
		t.Fatalf("bad password status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/login", `{"login":"alice","password":"secret"}`, ""); status != http.StatusOK {
		t.Fatalf("login status = %d", status)
	}

	if status, _ := call(router, http.MethodPost, "/api/user/orders", validOrder, ""); status != http.StatusUnauthorized {
		t.Fatalf("anon order status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", validOrder+"\n", tokenA); status != http.StatusAccepted {
		t.Fatalf("new order status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", validOrder, tokenA); status != http.StatusOK {
		t.Fatalf("repeat order status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", validOrder, tokenB); status != http.StatusConflict {
		t.Fatalf("foreign order status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", "79927398714", tokenA); status != http.StatusUnprocessableEntity {
		t.Fatalf("bad luhn status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", "   ", tokenA); status != http.StatusBadRequest {
		t.Fatalf("empty order status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", secondOrder, tokenA); status != http.StatusAccepted {
		t.Fatalf("second order status = %d", status)
	}

	if status, _ := call(router, http.MethodGet, "/api/user/orders", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("anon list status = %d", status)
	}
	status, body := call(router, http.MethodGet, "/api/user/orders", "", tokenB)
	if status != http.StatusNoContent {
		t.Fatalf("empty orders status = %d, body = %s", status, body)
	}
	status, body = call(router, http.MethodGet, "/api/user/orders", "", tokenA)
	if status != http.StatusOK {
		t.Fatalf("orders status = %d", status)
	}
	var orders []map[string]any
	if err := json.Unmarshal([]byte(body), &orders); err != nil {
		t.Fatal(err)
	}
	if len(orders) != 2 || orders[0]["number"] != secondOrder || orders[1]["number"] != validOrder {
		t.Fatalf("orders = %+v", orders)
	}
	if _, ok := orders[0]["accrual"]; ok {
		t.Fatal("new order must not contain accrual")
	}
	if _, err := time.Parse(time.RFC3339, orders[0]["uploaded_at"].(string)); err != nil {
		t.Fatal(err)
	}

	balance := decodeBalance(t, router, tokenA)
	if balance.Current != 0 || balance.Withdrawn != 0 {
		t.Fatalf("balance = %+v", balance)
	}
	if err := store.ApplyAccrual(t.Context(), validOrder, model.StatusProcessed, 500.5, true); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyAccrual(t.Context(), secondOrder, model.StatusInvalid, 0, false); err != nil {
		t.Fatal(err)
	}
	balance = decodeBalance(t, router, tokenA)
	if balance.Current != 500.5 || balance.Withdrawn != 0 {
		t.Fatalf("balance after accrual = %+v", balance)
	}

	status, body = call(router, http.MethodGet, "/api/user/orders", "", tokenA)
	if err := json.Unmarshal([]byte(body), &orders); err != nil || status != http.StatusOK {
		t.Fatalf("status = %d, err = %v", status, err)
	}
	processed := orders[1]
	if processed["status"] != model.StatusProcessed || processed["accrual"] != 500.5 {
		t.Fatalf("processed = %+v", processed)
	}
	if _, ok := orders[0]["accrual"]; ok || orders[0]["status"] != model.StatusInvalid {
		t.Fatalf("invalid = %+v", orders[0])
	}

	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"`+withdrawOrder+`","sum":600}`, tokenA); status != http.StatusPaymentRequired {
		t.Fatalf("insufficient status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"79927398714","sum":10}`, tokenA); status != http.StatusUnprocessableEntity {
		t.Fatalf("bad withdraw order status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"`+withdrawOrder+`","sum":0}`, tokenA); status != http.StatusBadRequest {
		t.Fatalf("zero sum status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"`+withdrawOrder+`","sum":42}`, tokenA); status != http.StatusOK {
		t.Fatalf("withdraw status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"`+withdrawOrder+`","sum":42}`, tokenA); status != http.StatusOK {
		t.Fatalf("repeat withdraw status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"`+withdrawOrder+`","sum":10}`, tokenA); status != http.StatusUnprocessableEntity {
		t.Fatalf("changed withdraw status = %d", status)
	}

	balance = decodeBalance(t, router, tokenA)
	if balance.Current != 458.5 || balance.Withdrawn != 42 {
		t.Fatalf("balance after withdraw = %+v", balance)
	}
	status, body = call(router, http.MethodGet, "/api/user/withdrawals", "", tokenA)
	var withdrawals []model.Withdrawal
	if err := json.Unmarshal([]byte(body), &withdrawals); err != nil || status != http.StatusOK || len(withdrawals) != 1 {
		t.Fatalf("status = %d, body = %s, err = %v", status, body, err)
	}
	if withdrawals[0].Order != withdrawOrder || withdrawals[0].Sum != 42 {
		t.Fatalf("withdrawal = %+v", withdrawals[0])
	}
	if _, err := time.Parse(time.RFC3339, bodyTime(t, body)); err != nil {
		t.Fatal(err)
	}
	if status, _ := call(router, http.MethodGet, "/api/user/withdrawals", "", tokenB); status != http.StatusNoContent {
		t.Fatalf("empty withdrawals status = %d", status)
	}
}

func TestRequestValidation(t *testing.T) {
	router := NewRouter(nil, newMemStore(), auth.NewManager(time.Hour, bcrypt.MinCost))
	cases := []struct {
		name, method, path, body string
		want                     int
	}{
		{name: "empty register", method: http.MethodPost, path: "/api/user/register", body: "", want: http.StatusBadRequest},
		{name: "bad json", method: http.MethodPost, path: "/api/user/register", body: "{", want: http.StatusBadRequest},
		{name: "empty password", method: http.MethodPost, path: "/api/user/login", body: `{"login":"a","password":""}`, want: http.StatusBadRequest},
		{name: "unknown user", method: http.MethodPost, path: "/api/user/login", body: `{"login":"nobody","password":"secret"}`, want: http.StatusUnauthorized},
		{name: "long password", method: http.MethodPost, path: "/api/user/register", body: `{"login":"long","password":"` + strings.Repeat("a", 73) + `"}`, want: http.StatusBadRequest},
		{name: "bad withdraw json", method: http.MethodPost, path: "/api/user/balance/withdraw", body: "{", want: http.StatusBadRequest},
	}
	token := register(t, router, "alice", "secret")
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			authToken := ""
			if strings.Contains(tt.path, "withdraw") {
				authToken = token
			}
			if status, _ := call(router, tt.method, tt.path, tt.body, authToken); status != tt.want {
				t.Fatalf("status = %d, want %d", status, tt.want)
			}
		})
	}

	req := httptest.NewRequest(http.MethodGet, "/api/user/balance", nil)
	req.Header.Set(auth.HeaderName, "Bearer not-a-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestRegisterHashFailureIsInternal(t *testing.T) {
	router := NewRouter(zap.NewNop(), newMemStore(), nil)
	status, _ := call(router, http.MethodPost, "/api/user/register", `{"login":"alice","password":"secret"}`, "")
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d", status)
	}
}

func TestGzipRegisterAndCookie(t *testing.T) {
	router := NewRouter(zap.NewNop(), newMemStore(), auth.NewManager(time.Hour, bcrypt.MinCost))
	payload, err := compress.Encode([]byte(`{"login":"gzip-user","password":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/user/register", bytes.NewReader(payload))
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	header := rec.Header().Get(auth.HeaderName)
	if !strings.HasPrefix(header, "Bearer ") {
		t.Fatalf("authorization = %q", header)
	}
	cookie := rec.Result().Cookies()
	if len(cookie) == 0 || cookie[0].Name != auth.CookieName || cookie[0].Value == "" {
		t.Fatalf("cookies = %+v", cookie)
	}

	balanceReq := httptest.NewRequest(http.MethodGet, "/api/user/balance", nil)
	balanceReq.AddCookie(cookie[0])
	balanceReq.Header.Set("Accept-Encoding", "gzip")
	balanceRec := httptest.NewRecorder()
	router.ServeHTTP(balanceRec, balanceReq)
	if balanceRec.Code != http.StatusOK {
		t.Fatalf("cookie status = %d", balanceRec.Code)
	}
	if balanceRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("balance response is not gzip")
	}
	reader, err := compress.NewReader(balanceRec.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	var balance model.Balance
	if err := json.Unmarshal(raw, &balance); err != nil {
		t.Fatalf("body = %s, err = %v", raw, err)
	}
}

func TestStorageErrors(t *testing.T) {
	store := newMemStore()
	store.failures["register"] = errors.New("db")
	store.failures["login"] = errors.New("db")
	store.failures["orders"] = errors.New("db")
	store.failures["add"] = errors.New("db")
	store.failures["balance"] = errors.New("db")
	store.failures["withdraw"] = errors.New("db")
	store.failures["withdrawals"] = errors.New("db")
	router := NewRouter(zap.NewNop(), store, auth.NewManager(time.Hour, bcrypt.MinCost))

	if status, _ := call(router, http.MethodPost, "/api/user/register", `{"login":"alice","password":"secret"}`, ""); status != http.StatusInternalServerError {
		t.Fatalf("register status = %d", status)
	}
	store.failures["register"] = nil
	store.failures["login"] = nil
	token := register(t, router, "alice", "secret")
	store.failures["login"] = errors.New("db")
	if status, _ := call(router, http.MethodPost, "/api/user/login", `{"login":"alice","password":"secret"}`, ""); status != http.StatusInternalServerError {
		t.Fatalf("login status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/orders", validOrder, token); status != http.StatusInternalServerError {
		t.Fatalf("add status = %d", status)
	}
	if status, _ := call(router, http.MethodGet, "/api/user/orders", "", token); status != http.StatusInternalServerError {
		t.Fatalf("orders status = %d", status)
	}
	if status, _ := call(router, http.MethodGet, "/api/user/balance", "", token); status != http.StatusInternalServerError {
		t.Fatalf("balance status = %d", status)
	}
	if status, _ := call(router, http.MethodPost, "/api/user/balance/withdraw", `{"order":"`+withdrawOrder+`","sum":1}`, token); status != http.StatusInternalServerError {
		t.Fatalf("withdraw status = %d", status)
	}
	if status, _ := call(router, http.MethodGet, "/api/user/withdrawals", "", token); status != http.StatusInternalServerError {
		t.Fatalf("withdrawals status = %d", status)
	}
}

func TestHugeOrderNumber(t *testing.T) {
	router := NewRouter(zap.NewNop(), newMemStore(), auth.NewManager(time.Hour, bcrypt.MinCost))
	token := register(t, router, "alice", "secret")
	if status, _ := call(router, http.MethodPost, "/api/user/orders", strings.Repeat("1", maxOrderBody), token); status != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", status)
	}
}

type memBalance struct {
	current   int64
	withdrawn int64
}

type memStore struct {
	mu          sync.Mutex
	nextID      int64
	clock       time.Time
	users       map[string]model.User
	orders      map[string]model.Order
	byUser      map[int64][]string
	balances    map[int64]memBalance
	withdrawals map[string]model.Withdrawal
	byWithdraw  map[int64][]string
	failures    map[string]error
}

func newMemStore() *memStore {
	return &memStore{
		nextID:      1,
		clock:       time.Date(2020, 12, 9, 16, 0, 0, 0, time.UTC),
		users:       map[string]model.User{},
		orders:      map[string]model.Order{},
		byUser:      map[int64][]string{},
		balances:    map[int64]memBalance{},
		withdrawals: map[string]model.Withdrawal{},
		byWithdraw:  map[int64][]string{},
		failures:    map[string]error{},
	}
}

func (m *memStore) fail(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failures[name]
}

func (m *memStore) tick() time.Time {
	m.clock = m.clock.Add(time.Second)
	return m.clock
}

func (m *memStore) Register(_ context.Context, login, passwordHash string) (int64, error) {
	if err := m.fail("register"); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[login]; ok {
		return 0, storage.ErrConflict
	}
	id := m.nextID
	m.nextID++
	m.users[login] = model.User{ID: id, Login: login, PasswordHash: passwordHash}
	m.balances[id] = memBalance{}
	return id, nil
}

func (m *memStore) UserByLogin(_ context.Context, login string) (model.User, error) {
	if err := m.fail("login"); err != nil {
		return model.User{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	user, ok := m.users[login]
	if !ok {
		return model.User{}, storage.ErrNotFound
	}
	return user, nil
}

func (m *memStore) AddOrder(_ context.Context, userID int64, number string) error {
	if err := m.fail("add"); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.orders[number]; ok {
		return &storage.OrderConflict{Order: existing}
	}
	order := model.Order{
		Number:     number,
		UserID:     userID,
		Status:     model.StatusNew,
		UploadedAt: model.Timestamp{Time: m.tick()},
	}
	m.orders[number] = order
	m.byUser[userID] = append(m.byUser[userID], number)
	return nil
}

func (m *memStore) Orders(_ context.Context, userID int64) ([]model.Order, error) {
	if err := m.fail("orders"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	numbers := m.byUser[userID]
	list := make([]model.Order, 0, len(numbers))
	for i := len(numbers) - 1; i >= 0; i-- {
		list = append(list, m.orders[numbers[i]])
	}
	return list, nil
}

func (m *memStore) Balance(_ context.Context, userID int64) (model.Balance, error) {
	if err := m.fail("balance"); err != nil {
		return model.Balance{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	balance := m.balances[userID]
	return model.Balance{
		Current:   model.FromCents(balance.current),
		Withdrawn: model.FromCents(balance.withdrawn),
	}, nil
}

func (m *memStore) Withdraw(_ context.Context, userID int64, order string, sum float64) error {
	if err := m.fail("withdraw"); err != nil {
		return err
	}
	cents := model.Cents(sum)
	if cents <= 0 {
		return storage.ErrInvalidAmount
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.withdrawals[order]; ok {
		if existing.UserID == userID && model.Cents(existing.Sum) == cents {
			return nil
		}
		return storage.ErrOrderUsed
	}
	balance := m.balances[userID]
	if balance.current < cents {
		return storage.ErrInsufficientFunds
	}
	balance.current -= cents
	balance.withdrawn += cents
	m.balances[userID] = balance
	m.withdrawals[order] = model.Withdrawal{
		Order:       order,
		Sum:         model.FromCents(cents),
		ProcessedAt: model.Timestamp{Time: m.tick()},
		UserID:      userID,
	}
	m.byWithdraw[userID] = append(m.byWithdraw[userID], order)
	return nil
}

func (m *memStore) Withdrawals(_ context.Context, userID int64) ([]model.Withdrawal, error) {
	if err := m.fail("withdrawals"); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	numbers := m.byWithdraw[userID]
	list := make([]model.Withdrawal, 0, len(numbers))
	for i := len(numbers) - 1; i >= 0; i-- {
		list = append(list, m.withdrawals[numbers[i]])
	}
	return list, nil
}

func (m *memStore) PendingOrders(context.Context, int) ([]model.Order, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]model.Order, 0, len(m.orders))
	for _, order := range m.orders {
		if order.Status == model.StatusNew || order.Status == model.StatusProcessing {
			list = append(list, order)
		}
	}
	return list, nil
}

func (m *memStore) ApplyAccrual(_ context.Context, number, status string, accrual float64, hasAccrual bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	order, ok := m.orders[number]
	if !ok || order.Status == model.StatusProcessed || order.Status == model.StatusInvalid {
		return nil
	}
	order.Status = status
	if status == model.StatusProcessed && hasAccrual {
		value := accrual
		if value < 0 {
			value = 0
		}
		order.Accrual = &value
		if cents := model.Cents(value); cents > 0 {
			balance := m.balances[order.UserID]
			balance.current += cents
			m.balances[order.UserID] = balance
		}
	}
	m.orders[number] = order
	return nil
}

func register(t *testing.T, router http.Handler, login, password string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(`{"login":"`+login+`","password":"`+password+`"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("register %s status = %d", login, rec.Code)
	}
	token := rec.Header().Get(auth.HeaderName)
	if token == "" {
		t.Fatal("register response has no token")
	}
	return token
}

func call(router http.Handler, method, path, body, token string) (int, string) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.Header.Set(auth.HeaderName, token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func decodeBalance(t *testing.T, router http.Handler, token string) model.Balance {
	t.Helper()
	status, body := call(router, http.MethodGet, "/api/user/balance", "", token)
	if status != http.StatusOK {
		t.Fatalf("balance status = %d, body = %s", status, body)
	}
	var balance model.Balance
	if err := json.Unmarshal([]byte(body), &balance); err != nil {
		t.Fatal(err)
	}
	return balance
}

func bodyTime(t *testing.T, body string) string {
	t.Helper()
	var items []map[string]any
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatal(err)
	}
	return items[0]["processed_at"].(string)
}
