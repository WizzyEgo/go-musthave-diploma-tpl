// Package database открывает пул соединений PostgreSQL и проверяет его доступность.
package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"go-loyalty-program/internal/retry"
)

// ErrNotConfigured — строка подключения пустая.
var ErrNotConfigured = errors.New("database is not configured")

// Client — пул database/sql с драйвером pgx.
type Client struct {
	db *sql.DB
}

// Open открывает пул по DSN. Соединение устанавливается при первом запросе или Ping.
func Open(dsn string) (*Client, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, ErrNotConfigured
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	return &Client{db: db}, nil
}

// DB возвращает пул для хранилища и миграций.
func (c *Client) DB() *sql.DB {
	if c == nil {
		return nil
	}
	return c.db
}

// Ping проверяет соединение и повторяет временные сетевые сбои.
func (c *Client) Ping(ctx context.Context) error {
	if c == nil || c.db == nil {
		return ErrNotConfigured
	}
	return retry.Do(ctx, func() error {
		err := c.db.PingContext(ctx)
		if retry.Postgres(err) {
			return retry.Retriable(err)
		}
		return err
	})
}

// Close закрывает пул. Повторный вызов и nil-клиент ошибок не дают.
func (c *Client) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}
