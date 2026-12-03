package handler

import (
	"errors"

	"go-loyalty-program/internal/server/storage"
)

func errorsIsConflict(err error) bool {
	return errors.Is(err, storage.ErrConflict)
}

func errorsIsNotFound(err error) bool {
	return errors.Is(err, storage.ErrNotFound)
}
