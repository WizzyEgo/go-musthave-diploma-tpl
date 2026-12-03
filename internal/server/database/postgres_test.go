package database

import (
	"context"
	"errors"
	"testing"
)

func TestOpenEmptyDSN(t *testing.T) {
	if _, err := Open("  "); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenAndCloseWithoutConnection(t *testing.T) {
	client, err := Open("postgres://user:pass@127.0.0.1:1/db?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if client.DB() == nil {
		t.Fatal("nil db")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNilClient(t *testing.T) {
	var client *Client
	if client.DB() != nil {
		t.Fatal("nil client db")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.Ping(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}
