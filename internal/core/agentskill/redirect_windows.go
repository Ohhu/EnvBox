package agentskill

import (
	"os"
	"syscall"
)

func redirected(info os.FileInfo) bool {
	// Go's os.fileStat.Sys returns *syscall.Win32FileAttributeData (not
	// *windows.ByHandleFileInformation). Fail closed on an unknown type.
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || data == nil || info.Mode()&os.ModeSymlink != 0 || data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
