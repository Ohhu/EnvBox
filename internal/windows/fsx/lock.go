//go:build windows

package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

var ErrBusy = errors.New("文件正在被其他操作修改，请稍后重试")

// WithExclusiveLock holds a share-denied Windows handle for the entire update.
// The OS releases it on process exit; the empty sidecar stays to avoid unlink races.
func WithExclusiveLock(path string, update func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	name, err := syscall.UTF16PtrFromString(path + ".lock")
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, syscall.Errno(32)) {
		return ErrBusy
	} // ERROR_SHARING_VIOLATION
	if err != nil {
		return &os.PathError{Op: "lock", Path: path, Err: err}
	}
	defer syscall.CloseHandle(h)
	return update()
}
