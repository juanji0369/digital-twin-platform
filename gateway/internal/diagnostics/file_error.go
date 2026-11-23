package diagnostics

import (
	"errors"
	"os"
	"syscall"
)

func FileErrorCode(err error, fallback string) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return "FILE_PERMISSION_DENIED"
	case errors.Is(err, syscall.EROFS):
		return "FILE_READ_ONLY"
	case errors.Is(err, syscall.ENOSPC):
		return "FILE_DISK_FULL"
	default:
		return fallback
	}
}
