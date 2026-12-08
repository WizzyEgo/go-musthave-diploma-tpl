// Package config читает адрес сервиса, строку подключения к PostgreSQL
// и адрес системы расчёта начислений из флагов и переменных окружения.
// Если заданы оба источника, переменная окружения перекрывает флаг.
package config

import (
	"flag"
	"io"
	"os"
	"strings"

	"github.com/caarlos0/env/v11"
)

const (
	// DefaultAddress — адрес HTTP-сервера, если не заданы флаг -a и RUN_ADDRESS.
	// Пустой хост слушает все интерфейсы: из контейнера и из-за балансировщика
	// запросы приходят не на loopback. Локально адрес сужается через
	// -a localhost:8080 или RUN_ADDRESS=localhost:8080.
	DefaultAddress = ":8080"
)

// Config — параметры запуска накопительной системы лояльности.
type Config struct {
	// Address — адрес и порт HTTP-сервера (флаг -a, переменная RUN_ADDRESS).
	Address string `env:"RUN_ADDRESS"`
	// DatabaseURI — строка подключения к PostgreSQL (флаг -d, переменная DATABASE_URI).
	DatabaseURI string `env:"DATABASE_URI"`
	// AccrualAddress — базовый URL системы расчёта начислений (флаг -r, переменная ACCRUAL_SYSTEM_ADDRESS).
	AccrualAddress string `env:"ACCRUAL_SYSTEM_ADDRESS"`
}

// Parse читает конфигурацию из аргументов процесса и окружения.
func Parse() (Config, error) {
	return parse(os.Args[1:], os.Stderr, nil)
}

func parse(args []string, output io.Writer, environ map[string]string) (Config, error) {
	cfg := Config{Address: DefaultAddress}

	fs := flag.NewFlagSet("gophermart", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&cfg.Address, "a", DefaultAddress, "адрес и порт HTTP-сервера")
	fs.StringVar(&cfg.DatabaseURI, "d", "", "строка подключения к PostgreSQL")
	fs.StringVar(&cfg.AccrualAddress, "r", "", "адрес системы расчёта начислений")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	if err := env.ParseWithOptions(&cfg, env.Options{Environment: environ}); err != nil {
		return Config{}, err
	}

	cfg.Address = strings.TrimSpace(cfg.Address)
	cfg.DatabaseURI = strings.TrimSpace(cfg.DatabaseURI)
	cfg.AccrualAddress = strings.TrimSpace(cfg.AccrualAddress)
	return cfg, nil
}
