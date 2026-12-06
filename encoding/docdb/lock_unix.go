//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package docdb

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockDatabase(path string, data *os.File) (*os.File, error) {
	info, err := data.Stat()
	if err != nil {
		return nil, err
	}
	if info.Sys().(*syscall.Stat_t).Nlink > 1 {
		return nil, errors.New("docdb: hard-linked database files are unsupported")
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("docdb: lock database: %w", err)
	}
	return f, nil
}
