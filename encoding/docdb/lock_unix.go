//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package docdb

import (
	"fmt"
	"os"
	"syscall"
)

func lockDatabase(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return withError(ErrLockDatabase, fmt.Errorf("docdb: lock database: %w", err))
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Sys().(*syscall.Stat_t).Nlink > 1 {
		return ErrHardLinkedDatabaseFilesUnsupported
	}
	return nil
}
