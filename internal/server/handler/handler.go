// Package handler публикует HTTP API накопительной системы лояльности «Гофермарт».
package handler

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"go-loyalty-program/internal/auth"
	"go-loyalty-program/internal/server/middleware"
	"go-loyalty-program/internal/server/storage"
)

type handlers struct {
	log    *zap.Logger
	store  storage.Storage
	tokens *auth.Manager
}

// NewRouter собирает маршруты API. Контракт ответов описан в API.md и в комментариях к хендлерам.
// POST /api/user/register и POST /api/user/login открыты.
// Остальные маршруты требуют JWT в заголовке Authorization или в cookie:
// POST и GET /api/user/orders, GET /api/user/balance,
// POST /api/user/balance/withdraw, GET /api/user/withdrawals.
func NewRouter(log *zap.Logger, store storage.Storage, tokens *auth.Manager) http.Handler {
	if log == nil {
		log = zap.NewNop()
	}
	h := &handlers{log: log, store: store, tokens: tokens}

	r := chi.NewRouter()
	r.Use(middleware.RequestLogger(log))
	r.Use(middleware.Gzip)
	r.Post("/api/user/register", h.register)
	r.Post("/api/user/login", h.login)

	r.Group(func(r chi.Router) {
		r.Use(middleware.Authenticate(tokens))
		r.Post("/api/user/orders", h.postOrder)
		r.Get("/api/user/orders", h.getOrders)
		r.Get("/api/user/balance", h.getBalance)
		r.Post("/api/user/balance/withdraw", h.withdraw)
		r.Get("/api/user/withdrawals", h.getWithdrawals)
	})
	return r
}

func writeJSON(log *zap.Logger, w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil && log != nil {
		log.Error("write json", zap.Error(err))
	}
}

func writeInternalError(log *zap.Logger, w http.ResponseWriter, msg string, err error) {
	if log == nil {
		log = zap.NewNop()
	}
	if err != nil {
		log.Error(msg, zap.Error(err))
	} else {
		log.Error(msg)
	}
	w.WriteHeader(http.StatusInternalServerError)
}
