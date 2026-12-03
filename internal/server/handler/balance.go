package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"go-loyalty-program/internal/luhn"
	"go-loyalty-program/internal/model"
	"go-loyalty-program/internal/server/middleware"
	"go-loyalty-program/internal/server/storage"
)

type withdrawRequest struct {
	Order string  `json:"order"`
	Sum   float64 `json:"sum"`
}

func (h *handlers) getBalance(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	balance, err := h.store.Balance(r.Context(), userID)
	if err != nil {
		writeInternalError(h.log, w, "get balance", err)
		return
	}
	writeJSON(h.log, w, http.StatusOK, balance)
}

func (h *handlers) withdraw(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	order, sum, ok := readWithdraw(w, r)
	if !ok {
		return
	}
	err := h.store.Withdraw(r.Context(), userID, order, sum)
	if err == nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	switch {
	case errors.Is(err, storage.ErrInsufficientFunds):
		w.WriteHeader(http.StatusPaymentRequired)
	case errors.Is(err, storage.ErrOrderUsed):
		w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, storage.ErrInvalidAmount):
		w.WriteHeader(http.StatusBadRequest)
	default:
		writeInternalError(h.log, w, "withdraw", err)
	}
}

func (h *handlers) getWithdrawals(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	items, err := h.store.Withdrawals(r.Context(), userID)
	if err != nil {
		writeInternalError(h.log, w, "list withdrawals", err)
		return
	}
	if len(items) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(h.log, w, http.StatusOK, items)
}

func readWithdraw(w http.ResponseWriter, r *http.Request) (string, float64, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return "", 0, false
	}
	var req withdrawRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return "", 0, false
	}
	if req.Sum <= 0 || model.Cents(req.Sum) <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		return "", 0, false
	}
	order := strings.TrimSpace(req.Order)
	if !luhn.Valid(order) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return "", 0, false
	}
	return order, req.Sum, true
}
