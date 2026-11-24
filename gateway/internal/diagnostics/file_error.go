package diagnostics

import (
	"errors"
	"os"
	"syscall"
)

func FileErrorCode(err error, fallback string) string {
	// 将操作系统的文件错误转换为网关状态码，未单独识别的错误使用调用方提供的状态码。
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
