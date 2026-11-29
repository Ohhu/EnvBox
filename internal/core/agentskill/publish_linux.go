package agentskill

import (
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

func publishNoReplace(parent, stage *os.File) error {
	defer runtime.KeepAlive(parent)
	fd := int(parent.Fd())
	return unix.Renameat2(fd, stage.Name(), fd, installName, unix.RENAME_NOREPLACE)
}
