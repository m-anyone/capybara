package update

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"syscall"
)

// 每个实际写入的文件系统留出 4 MiB, 供系统配置、目录元数据及更新期间的其他写入使用.
const systemReserve int64 = 4 << 20

// SpaceError 只返回分区用途和检查当时的字节数. 同一分区合并计算容量.
type SpaceError struct {
	Target         string `json:"target"`
	RequiredBytes  int64  `json:"requiredBytes"`
	AvailableBytes int64  `json:"availableBytes"`
}

func (*SpaceError) Error() string { return "update: insufficient free space" }
func (*SpaceError) Unwrap() error { return ErrStorage }

type volume struct {
	device           uint64
	block, available int64
}

// 在写入目录读取可用块数, 使用 Bavail 保留文件系统为特权进程预留的空间.
// OpenWrt 使用 overlay 时, 旧程序可能位于只读层, 新程序写入目录的可写层.
func readVolume(dir string) (volume, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return volume{}, ErrStorage
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return volume{}, ErrStorage
	}
	block := int64(fs.Bsize)
	if block <= 0 || block > math.MaxInt32 || uint64(fs.Bavail) > uint64(math.MaxInt64/block) {
		return volume{}, ErrStorage
	}
	return volume{device: uint64(info.Sys().(*syscall.Stat_t).Dev), block: block, available: int64(fs.Bavail) * block}, nil
}

func (v volume) allocated(bytes int64) int64 {
	return (bytes + v.block - 1) / v.block * v.block
}

func (v volume) require(target string, bytes int64) error {
	required := bytes + systemReserve
	if v.available < required {
		return &SpaceError{Target: target, RequiredBytes: required, AvailableBytes: v.available}
	}
	return nil
}

// 以主库和可能存在的 WAL 估算快照大小. 重新检查时读取最新大小, 覆盖等待确认期间的增长.
func databaseSize(path string) (int64, error) {
	var size int64
	for _, suffix := range []string{"", "-wal"} {
		info, err := os.Lstat(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > math.MaxInt64/8 {
			return 0, ErrStorage
		}
		size += info.Size()
	}
	if size == 0 {
		return 0, ErrStorage
	}
	return size, nil
}

// 压缩包以流式方式读取, 只计算还未写入的程序大小. 重启前候选程序已经落盘,
// 此时传入 0. 数据库额外预留一份快照和一份迁移日志空间.
func (p *Program) checkSpace(binarySize int64) error {
	size, err := databaseSize(p.database)
	if err != nil {
		return err
	}
	program, err := p.probeVolume(filepath.Dir(p.path))
	if err != nil {
		return ErrStorage
	}
	db, err := p.probeVolume(filepath.Dir(p.database))
	if err != nil {
		return ErrStorage
	}
	binary := program.allocated(binarySize)
	snapshotAndMigration := 2 * db.allocated(size)
	if program.device == db.device {
		program.available = min(program.available, db.available)
		return program.require("shared", binary+snapshotAndMigration)
	}
	if err := program.require("program", binary); err != nil {
		return err
	}
	return db.require("database", snapshotAndMigration)
}

// 文件创建或写入失败后按完整程序的需求复查, 为下载途中耗尽空间的情况提供容量提示.
func (p *Program) writeFailure(size int64) error {
	if err := p.checkSpace(size); err != nil {
		return err
	}
	return ErrStorage
}
