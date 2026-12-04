package spool

import (
	"errors"
	"os"
	"syscall"

	"github.com/mattn/go-sqlite3"
)

func ErrorCode(err error, fallback string) string {
	if err == nil {
		return ""
	}
	var e sqlite3.Error
	if errors.As(err, &e) {
		switch e.Code {
		case sqlite3.ErrFull:
			return "COLLECTION_DB_DISK_FULL"
		case sqlite3.ErrReadonly:
			return "COLLECTION_DB_READ_ONLY"
		case sqlite3.ErrBusy, sqlite3.ErrLocked:
			return "COLLECTION_DB_LOCKED"
		case sqlite3.ErrCorrupt:
			return "COLLECTION_DB_CORRUPTED"
		case sqlite3.ErrNotADB, sqlite3.ErrFormat:
			return "COLLECTION_DB_INCOMPATIBLE"
		case sqlite3.ErrPerm, sqlite3.ErrAuth:
			return "COLLECTION_DB_PERMISSION_DENIED"
		}
	}
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return "COLLECTION_DB_DISK_FULL"
	case errors.Is(err, syscall.EROFS):
		return "COLLECTION_DB_READ_ONLY"
	case errors.Is(err, os.ErrPermission):
		return "COLLECTION_DB_PERMISSION_DENIED"
	}
	return fallback
}
