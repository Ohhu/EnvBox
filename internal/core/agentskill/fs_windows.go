package agentskill

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The volume root is the only absolute open. Profile and bundle components,
// including all mutations, are then addressed relative to directory handles.
func openVolume(name string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return checkOpened(h, name, true)
}

func checkOpened(h windows.Handle, name string, directory bool) (*os.File, error) {
	f := os.NewFile(uintptr(h), name)
	st, err := f.Stat()
	if err == nil && (redirected(st) || directory && !st.IsDir() || !directory && !st.Mode().IsRegular()) {
		err = errConflict
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// NtCreateFile opens exactly one component. FILE_OPEN_REPARSE_POINT opens the
// link itself; check its attributes on that same handle before using it.
func nativeOpen(parent *os.File, name string, access, disposition, kind, share uint32) (windows.Handle, error) {
	component, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(parent.Fd()), ObjectName: component, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	err = windows.NtCreateFile(&h, access|windows.SYNCHRONIZE, &oa, &windows.IO_STATUS_BLOCK{}, nil,
		windows.FILE_ATTRIBUTE_NORMAL, share, disposition, kind|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	runtime.KeepAlive(parent)
	return h, fileError(err)
}

func fileError(err error) error {
	switch err {
	case windows.STATUS_NOT_A_DIRECTORY, windows.STATUS_FILE_IS_A_DIRECTORY, windows.STATUS_REPARSE_POINT_ENCOUNTERED:
		return errConflict
	}
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}

const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func openAt(parent *os.File, name string, mode openMode) (*os.File, error) {
	access, disposition := uint32(windows.FILE_GENERIC_READ), uint32(windows.FILE_OPEN)
	kind, share := uint32(windows.FILE_DIRECTORY_FILE), uint32(shareAll)
	switch mode {
	case ensureDir:
		// In addition to relative opens, pin the installation parent against rename.
		disposition, share = windows.FILE_OPEN_IF, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE
	case newDir:
		// Keep the stage itself pinned against renames from creation to publish.
		access |= windows.DELETE
		disposition, share = windows.FILE_CREATE, windows.FILE_SHARE_READ
	case readFile:
		kind = windows.FILE_NON_DIRECTORY_FILE
	case newFile:
		access, disposition, kind = windows.FILE_GENERIC_WRITE, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE
	}
	h, err := nativeOpen(parent, name, access, disposition, kind, share)
	if err != nil {
		return nil, err
	}
	if mode == newDir || mode == newFile { // FILE_CREATE returned a brand-new object
		return os.NewFile(uintptr(h), name), nil
	}
	return checkOpened(h, name, kind == windows.FILE_DIRECTORY_FILE)
}

func publishNoReplace(parent, stage *os.File) error {
	// FILE_RENAME_INFORMATION with a fixed, relative UTF-16 destination.
	// ReplaceIfExists stays FALSE, even for an empty existing directory.
	var info struct {
		ReplaceIfExists byte
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [len(installName)]uint16
	}
	info.RootDirectory = windows.Handle(parent.Fd())
	info.FileNameLength = uint32(len(info.FileName) * 2)
	for n, r := range installName { // constant ASCII name
		info.FileName[n] = uint16(r)
	}
	err := windows.NtSetInformationFile(windows.Handle(stage.Fd()), &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)), windows.FileRenameInformation)
	runtime.KeepAlive(parent)
	runtime.KeepAlive(stage)
	return fileError(err)
}

func markDelete(h windows.Handle) error {
	remove := byte(1) // FILE_DISPOSITION_INFORMATION.DeleteFile
	return fileError(windows.NtSetInformationFile(h, &windows.IO_STATUS_BLOCK{}, &remove, 1, windows.FileDispositionInformation))
}

func removeFile(dir *os.File, name string) error {
	h, err := nativeOpen(dir, name, windows.DELETE, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE, shareAll)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return markDelete(h)
}

func removeStage(_, stage *os.File) error {
	defer runtime.KeepAlive(stage)
	return markDelete(windows.Handle(stage.Fd()))
}
