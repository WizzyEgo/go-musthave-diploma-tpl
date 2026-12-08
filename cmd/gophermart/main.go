// Команда gophermart запускает накопительную систему лояльности «Гофермарт».
//
//	gophermart -a localhost:8080 -d postgres://user:pass@localhost:5432/gophermart?sslmode=disable -r http://localhost:8081
//
// Те же параметры задаются переменными RUN_ADDRESS, DATABASE_URI и ACCRUAL_SYSTEM_ADDRESS.
// По умолчанию сервер слушает :8080 на всех интерфейсах.
// Переменные окружения перекрывают флаги.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"go-loyalty-program/internal/accrual"
	"go-loyalty-program/internal/auth"
	"go-loyalty-program/internal/server/config"
	"go-loyalty-program/internal/server/database"
	"go-loyalty-program/internal/server/handler"
	"go-loyalty-program/internal/server/logger"
	"go-loyalty-program/internal/server/storage"
)

func main() {
	os.Exit(run())
}

func run() int {
	cfg, err := config.Parse()
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(os.Stderr, "parse config: %v\n", err)
		return 2
	}
	if cfg.Address == "" || cfg.DatabaseURI == "" {
		fmt.Fprintln(os.Stderr, "address and database uri are required")
		return 2
	}

	log, err := logger.New("info")
	if err != nil {
		fmt.Fprintf(os.Stderr, "init logger: %v\n", err)
		return 1
	}
	defer func() { _ = log.Sync() }()

	log.Info("server starting",
		zap.String("address", cfg.Address),
		zap.Bool("accrual", cfg.AccrualAddress != ""),
	)

	db, err := database.Open(cfg.DatabaseURI)
	if err != nil {
		log.Error("open database", zap.Error(err))
		return 1
	}
	defer func() { _ = db.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pingCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = db.Ping(pingCtx)
	cancel()
	if err != nil {
		log.Error("ping database", zap.Error(err))
		return 1
	}

	store, err := storage.NewPostgres(db.DB(), log.Named("storage"))
	if err != nil {
		log.Error("init storage", zap.Error(err))
		return 1
	}

	if cfg.AccrualAddress != "" {
		client, err := accrual.NewClient(cfg.AccrualAddress, log.Named("accrual"))
		if err != nil {
			log.Error("init accrual client", zap.Error(err))
			return 1
		}
		worker := accrual.NewWorker(log.Named("accrual"), store, client, accrual.DefaultInterval)
		go worker.Run(ctx)
	} else {
		log.Warn("accrual system address is empty, orders will stay NEW")
	}

	tokens := auth.NewManager(auth.TokenTTL, bcrypt.DefaultCost)
	srv := &http.Server{
		Addr:              cfg.Address,
		Handler:           handler.NewRouter(log.Named("http"), store, tokens),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Error("shutdown server", zap.Error(err))
		}
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("start server", zap.Error(err))
		return 1
	}
	return 0
}
