//go:build darwin || linux

package agentskill

import (
	"errors"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func openVolume(name string) (*os.File, error) { return os.Open(name) }

func openAt(parent *os.File, name string, mode openMode) (*os.File, error) {
	defer runtime.KeepAlive(parent)
	pfd := int(parent.Fd())
	if mode == ensureDir || mode == newDir {
		err := unix.Mkdirat(pfd, name, 0700)
		if err != nil && !(mode == ensureDir && errors.Is(err, unix.EEXIST)) {
			return nil, err
		}
	}
	flags := unix.O_CLOEXEC | unix.O_NOFOLLOW
	switch mode {
	case readDir, ensureDir, newDir:
		flags |= unix.O_RDONLY | unix.O_DIRECTORY
	case readFile:
		flags |= unix.O_RDONLY | unix.O_NONBLOCK // never block on a FIFO posing as a regular file
	case newFile:
		flags |= unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Openat(pfd, name, flags, 0600)
	if err != nil {
		if mode == newDir {
			err = errors.Join(err, unix.Unlinkat(pfd, name, unix.AT_REMOVEDIR))
		}
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return nil, errConflict
		}
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func removeFile(dir *os.File, name string) error {
	defer runtime.KeepAlive(dir)
	return unix.Unlinkat(int(dir.Fd()), name, 0)
}

func removeStage(parent, stage *os.File) error {
	defer runtime.KeepAlive(parent)
	defer runtime.KeepAlive(stage)
	var opened, named unix.Stat_t
	if err := unix.Fstat(int(stage.Fd()), &opened); err != nil {
		return err
	}
	if err := unix.Fstatat(int(parent.Fd()), stage.Name(), &named, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if opened.Dev != named.Dev || opened.Ino != named.Ino {
		return errConflict
	}
	return unix.Unlinkat(int(parent.Fd()), stage.Name(), unix.AT_REMOVEDIR)
}
