package atomicfile

import "golang.org/x/sys/unix"

// RenameNew 在 macOS 本机调试时使用与 Linux 相同的独占改名语义.
func RenameNew(oldPath, newPath string) error {
	return unix.RenamexNp(oldPath, newPath, unix.RENAME_EXCL)
}
