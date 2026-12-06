//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package docdb

import (
	"errors"
	"os"
)

func lockDatabase(*os.File) error {
	return errors.New("docdb: exclusive file access is unsupported on this platform")
}
