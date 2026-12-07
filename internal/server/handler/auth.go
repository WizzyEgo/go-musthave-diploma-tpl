package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"go-loyalty-program/internal/auth"
)

type credentials struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// register обрабатывает POST /api/user/register.
// Тело — JSON с полями login и password. Логин не длиннее 255 символов, пароль не длиннее 72 байт.
// 200 — пользователь создан и аутентифицирован: заголовок Authorization: Bearer и cookie Authorization.
// 400 — неверное тело или слишком длинные логин или пароль. 409 — логин занят. 500 — сбой хранилища или хеширования.
func (h *handlers) register(w http.ResponseWriter, r *http.Request) {
	login, password, ok := readCredentials(w, r)
	if !ok {
		return
	}
	hash, err := h.tokens.Hash(password)
	if err != nil {
		if errors.Is(err, auth.ErrPassword) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeInternalError(h.log, w, "hash password", err)
		return
	}
	userID, err := h.store.Register(r.Context(), login, hash)
	if err != nil {
		if errorsIsConflict(err) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		writeInternalError(h.log, w, "register user", err)
		return
	}
	h.authenticate(w, userID)
}

// login обрабатывает POST /api/user/login.
// Тело — JSON с полями login и password.
// 200 — пара верна, токен кладётся в заголовок Authorization и в cookie. 400 — неверное тело.
// 401 — пользователя нет или пароль не совпал. 500 — сбой хранилища.
func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	login, password, ok := readCredentials(w, r)
	if !ok {
		return
	}
	user, err := h.store.UserByLogin(r.Context(), login)
	if err != nil {
		if errorsIsNotFound(err) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeInternalError(h.log, w, "login user", err)
		return
	}
	if !h.tokens.Check(user.PasswordHash, password) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	h.authenticate(w, user.ID)
}

func (h *handlers) authenticate(w http.ResponseWriter, userID int64) {
	token, err := h.tokens.Issue(userID)
	if err != nil {
		writeInternalError(h.log, w, "issue token", err)
		return
	}
	setAuth(w, token, h.tokens.TTL())
	w.WriteHeader(http.StatusOK)
}

func setAuth(w http.ResponseWriter, token string, ttl time.Duration) {
	w.Header().Set(auth.HeaderName, "Bearer "+token)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

func readCredentials(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || len(bytes.TrimSpace(body)) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return "", "", false
	}
	var creds credentials
	if err := json.Unmarshal(body, &creds); err != nil || creds.Login == "" || creds.Password == "" || len(creds.Login) > 255 {
		w.WriteHeader(http.StatusBadRequest)
		return "", "", false
	}
	return creds.Login, creds.Password, true
}
