package handler

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"go-loyalty-program/internal/luhn"
	"go-loyalty-program/internal/model"
	"go-loyalty-program/internal/server/middleware"
	"go-loyalty-program/internal/server/storage"
)

const maxOrderBody = 4096

func (h *handlers) postOrder(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	number, ok := readOrderNumber(w, r)
	if !ok {
		return
	}

	err := h.store.AddOrder(r.Context(), userID, number)
	if err == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var conflict *storage.OrderConflict
	if errors.As(err, &conflict) {
		if conflict.Order.UserID == userID {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusConflict)
		return
	}
	writeInternalError(h.log, w, "add order", err)
}

func (h *handlers) getOrders(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.UserID(r.Context())
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	orders, err := h.store.Orders(r.Context(), userID)
	if err != nil {
		writeInternalError(h.log, w, "list orders", err)
		return
	}
	if len(orders) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	public := make([]model.Order, len(orders))
	for i, order := range orders {
		public[i] = model.PublicOrder(order)
	}
	writeJSON(h.log, w, http.StatusOK, public)
}

func readOrderNumber(w http.ResponseWriter, r *http.Request) (string, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxOrderBody))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return "", false
	}
	if len(body) >= maxOrderBody {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return "", false
	}
	number := strings.TrimSpace(string(body))
	if number == "" {
		w.WriteHeader(http.StatusBadRequest)
		return "", false
	}
	if !luhn.Valid(number) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return "", false
	}
	return number, true
}
