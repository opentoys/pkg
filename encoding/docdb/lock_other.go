//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package docdb

import "os"

func lockDatabase(*os.File) error {
	return ErrExclusiveFileAccessIsUnsupportedOnThisPlatform
}
