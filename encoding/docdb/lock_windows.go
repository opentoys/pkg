package docdb

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func lockDatabase(path string, data *os.File) (*os.File, error) {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(data.Fd()), &info); err != nil {
		return nil, err
	}
	if info.NumberOfLinks > 1 {
		return nil, errors.New("docdb: hard-linked database files are unsupported")
	}

	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// No sharing keeps the sidecar exclusively open until Close or process exit.
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("docdb: lock database: %w", err)
	}
	return os.NewFile(uintptr(handle), path), nil
}
