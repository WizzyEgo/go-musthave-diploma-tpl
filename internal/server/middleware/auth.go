package middleware

import (
	"context"
	"net/http"

	"go-loyalty-program/internal/auth"
)

type userIDKey struct{}

// WithUserID кладёт идентификатор пользователя в контекст запроса.
func WithUserID(ctx context.Context, userID int64) context.Context {
	return context.WithValue(ctx, userIDKey{}, userID)
}

// UserID возвращает идентификатор пользователя, которого пустила Authenticate.
func UserID(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	id, ok := ctx.Value(userIDKey{}).(int64)
	return id, ok && id > 0
}

// Authenticate пропускает только запрос с действующим JWT из заголовка или cookie.
// Иначе отвечает 401 и не вызывает следующий обработчик.
func Authenticate(tokens *auth.Manager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tokens == nil {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			userID, err := tokens.Parse(auth.TokenFromRequest(r))
			if err != nil {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithUserID(r.Context(), userID)))
		})
	}
}
