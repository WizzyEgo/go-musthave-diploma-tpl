// Package auth выпускает JWT, проверяет пароли и достаёт токен из HTTP-запроса.
// Пароли хранятся только как bcrypt-хеш. Токен подписывается HMAC-SHA256.
package auth

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	// TokenTTL — срок жизни выданного токена.
	TokenTTL = 24 * time.Hour
	// CookieName — имя cookie, в которую кладётся токен без префикса Bearer.
	CookieName = "Authorization"
	// HeaderName — заголовок, через который клиент передаёт токен.
	HeaderName = "Authorization"

	tokenSecret = "gophermart-loyalty-hs256-key"
)

// ErrToken — токен пустой, просрочен или подписан другим ключом.
var ErrToken = errors.New("invalid token")

// ErrPassword — пароль пустой или длиннее ограничения bcrypt (72 байта).
var ErrPassword = errors.New("invalid password")

// Manager выпускает и проверяет токены и хеши паролей одного сервиса.
type Manager struct {
	secret []byte
	ttl    time.Duration
	cost   int
}

// NewManager создаёт менеджер. Неположительный ttl заменяется на TokenTTL.
// cost вне диапазона bcrypt заменяется на bcrypt.DefaultCost.
func NewManager(ttl time.Duration, cost int) *Manager {
	if ttl <= 0 {
		ttl = TokenTTL
	}
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		cost = bcrypt.DefaultCost
	}
	return &Manager{
		secret: []byte(tokenSecret),
		ttl:    ttl,
		cost:   cost,
	}
}

// TTL возвращает срок жизни токена, который записывается в cookie.
func (m *Manager) TTL() time.Duration {
	if m == nil || m.ttl <= 0 {
		return TokenTTL
	}
	return m.ttl
}

// Hash возвращает bcrypt-хеш пароля.
func (m *Manager) Hash(password string) (string, error) {
	if m == nil {
		return "", errors.New("auth manager is nil")
	}
	if password == "" || len(password) > 72 {
		return "", ErrPassword
	}
	sum, err := bcrypt.GenerateFromPassword([]byte(password), m.cost)
	if err != nil {
		return "", err
	}
	return string(sum), nil
}

// Check сравнивает пароль с сохранённым хешем.
func (m *Manager) Check(hash, password string) bool {
	if m == nil || hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// Issue подписывает токен с идентификатором пользователя в claim sub.
func (m *Manager) Issue(userID int64) (string, error) {
	if m == nil {
		return "", errors.New("auth manager is nil")
	}
	if userID <= 0 {
		return "", errors.New("user id is empty")
	}
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(userID, 10),
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(m.TTL())),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(m.secret)
}

// Parse проверяет подпись и срок токена и возвращает идентификатор пользователя.
func (m *Manager) Parse(token string) (int64, error) {
	if m == nil {
		return 0, ErrToken
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return 0, ErrToken
	}

	parsed, err := jwt.ParseWithClaims(token, &jwt.RegisteredClaims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, ErrToken
		}
		return m.secret, nil
	})
	if err != nil || parsed == nil || !parsed.Valid {
		return 0, ErrToken
	}
	claims, ok := parsed.Claims.(*jwt.RegisteredClaims)
	if !ok {
		return 0, ErrToken
	}
	id, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrToken
	}
	return id, nil
}

// TokenFromRequest читает токен из заголовка Authorization (с префиксом Bearer или без него),
// а если заголовка нет — из cookie CookieName.
func TokenFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	header := strings.TrimSpace(r.Header.Get(HeaderName))
	if header != "" {
		const prefix = "bearer "
		if len(header) > len(prefix) && strings.EqualFold(header[:len(prefix)], prefix) {
			return strings.TrimSpace(header[len(prefix):])
		}
		return header
	}
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}
