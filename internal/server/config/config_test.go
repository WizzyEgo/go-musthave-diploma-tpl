package config

import (
	"errors"
	"flag"
	"io"
	"testing"
)

func TestParseDefaults(t *testing.T) {
	cfg, err := parse(nil, io.Discard, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != DefaultAddress {
		t.Fatalf("address = %q", cfg.Address)
	}
	if cfg.DatabaseURI != "" || cfg.AccrualAddress != "" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseFlags(t *testing.T) {
	cfg, err := parse([]string{
		"-a", "127.0.0.1:9090",
		"-d", "postgres://localhost/db",
		"-r", "http://accrual:8081",
	}, io.Discard, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "127.0.0.1:9090" || cfg.DatabaseURI != "postgres://localhost/db" || cfg.AccrualAddress != "http://accrual:8081" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestParseEnvOverridesFlags(t *testing.T) {
	cfg, err := parse([]string{"-a", "127.0.0.1:9090"}, io.Discard, map[string]string{
		"RUN_ADDRESS":            "localhost:7777",
		"DATABASE_URI":           "postgres://env/db",
		"ACCRUAL_SYSTEM_ADDRESS": "http://env:1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "localhost:7777" || cfg.DatabaseURI != "postgres://env/db" || cfg.AccrualAddress != "http://env:1" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestParseTrimsSpaces(t *testing.T) {
	cfg, err := parse(nil, io.Discard, map[string]string{
		"RUN_ADDRESS": "  :8080  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != ":8080" {
		t.Fatalf("address = %q", cfg.Address)
	}
}

func TestParseHelp(t *testing.T) {
	_, err := parse([]string{"-h"}, io.Discard, map[string]string{})
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("err = %v", err)
	}
}
