package layout

import "golang.org/x/sys/unix"

// Exchange 在本机隔离测试中复现 Linux 目录和链接的原子交换.
func Exchange(old, next string) error {
	return unix.RenamexNp(old, next, unix.RENAME_SWAP)
}
