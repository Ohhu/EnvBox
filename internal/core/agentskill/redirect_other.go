//go:build !windows

package agentskill

import "os"

func redirected(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
