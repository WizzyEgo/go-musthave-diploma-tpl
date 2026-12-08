package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

func TestHashAndCheck(t *testing.T) {
	m := NewManager(time.Hour, bcrypt.MinCost)
	hash, err := m.Hash("secret")
	if err != nil {
		t.Fatal(err)
	}
	if !m.Check(hash, "secret") {
		t.Fatal("expected password to match")
	}
	if m.Check(hash, "other") {
		t.Fatal("expected password mismatch")
	}
	if _, err := m.Hash(""); err == nil {
		t.Fatal("empty password must fail")
	}
	if _, err := m.Hash(string(make([]byte, 73))); err == nil {
		t.Fatal("long password must fail")
	}
	if m.Check("", "secret") {
		t.Fatal("empty hash must not match")
	}
}

func TestIssueAndParse(t *testing.T) {
	m := NewManager(time.Hour, bcrypt.MinCost)
	token, err := m.Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	id, err := m.Parse(token)
	if err != nil {
		t.Fatal(err)
	}
	if id != 42 {
		t.Fatalf("id = %d, want 42", id)
	}
	if _, err := m.Parse(""); err == nil {
		t.Fatal("empty token must fail")
	}
	if _, err := m.Parse("not-a-token"); err == nil {
		t.Fatal("garbage token must fail")
	}
	if _, err := m.Issue(0); err == nil {
		t.Fatal("empty user id must fail")
	}
}

func TestParseExpiredAndForeignToken(t *testing.T) {
	m := NewManager(time.Hour, bcrypt.MinCost)
	expired := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   "7",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
	})
	signed, err := expired.SignedString([]byte(tokenSecret))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Parse(signed); err == nil {
		t.Fatal("expired token must fail")
	}

	foreign := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   "7",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	signed, err = foreign.SignedString([]byte("other-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Parse(signed); err == nil {
		t.Fatal("foreign token must fail")
	}
}

func TestTokenFromRequest(t *testing.T) {
	if TokenFromRequest(nil) != "" {
		t.Fatal("nil request must return empty token")
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderName, "Bearer abc")
	if got := TokenFromRequest(req); got != "abc" {
		t.Fatalf("bearer token = %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderName, "raw-token")
	if got := TokenFromRequest(req); got != "raw-token" {
		t.Fatalf("raw token = %q", got)
	}

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: "from-cookie"})
	if got := TokenFromRequest(req); got != "from-cookie" {
		t.Fatalf("cookie token = %q", got)
	}
}

func TestDefaults(t *testing.T) {
	m := NewManager(0, 0)
	if m.TTL() != TokenTTL {
		t.Fatalf("ttl = %s, want %s", m.TTL(), TokenTTL)
	}
	var nilManager *Manager
	if nilManager.TTL() != TokenTTL {
		t.Fatal("nil manager ttl")
	}
	if _, err := nilManager.Hash("x"); err == nil {
		t.Fatal("nil hash must fail")
	}
	if nilManager.Check("h", "p") {
		t.Fatal("nil check must fail")
	}
	if _, err := nilManager.Issue(1); err == nil {
		t.Fatal("nil issue must fail")
	}
	if _, err := nilManager.Parse("x"); err == nil {
		t.Fatal("nil parse must fail")
	}
}
