//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package docdb

import (
	"errors"
	"os"
)

func lockDatabase(string, *os.File) (*os.File, error) {
	return nil, errors.New("docdb: exclusive file locking is unsupported on this platform")
}
