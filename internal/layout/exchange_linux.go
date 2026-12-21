package layout

import "golang.org/x/sys/unix"

// Exchange 原子交换旧入口与新链接, 使迁移期间的路径始终可用.
func Exchange(old, next string) error {
	return unix.Renameat2(unix.AT_FDCWD, old, unix.AT_FDCWD, next, unix.RENAME_EXCHANGE)
}
