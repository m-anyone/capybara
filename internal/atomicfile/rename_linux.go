package atomicfile

import "golang.org/x/sys/unix"

// RenameNew 将临时文件原子改名, 目标已存在时保留两份文件并返回 EEXIST.
// 调用方在改名前同步文件, 成功后同步所在目录.
func RenameNew(oldPath, newPath string) error {
	return unix.Renameat2(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath, unix.RENAME_NOREPLACE)
}
