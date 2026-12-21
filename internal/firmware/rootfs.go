package firmware

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type rootFS struct {
	Device, MajorMinor   string
	Start, Sectors       uint64 // sysfs 以 512 字节扇区记录分区位置和长度.
	EFIStart, EFISectors uint64
	Bytes, BlockSize     uint64 // ext4 超级块给出的总容量和文件系统块大小.
}

// df 的容量扣除了文件系统元数据. 扩容以分区开头 1024 字节后的 ext4 主超级块为准.
func readExt4(r io.ReaderAt) (bytes, blockSize uint64, err error) {
	var sb [1024]byte
	if n, err := r.ReadAt(sb[:], 1024); n != len(sb) || err != nil && err != io.EOF {
		return 0, 0, os.ErrInvalid
	}
	le := binary.LittleEndian
	shift := le.Uint32(sb[0x18:])
	if le.Uint16(sb[0x38:]) != 0xef53 || shift > 6 {
		return 0, 0, os.ErrInvalid
	}
	blockSize = 1024 << shift
	blocks := uint64(le.Uint32(sb[0x04:]))
	// EXT4_FEATURE_INCOMPAT_64BIT 启用时合并 s_blocks_count_hi.
	if le.Uint32(sb[0x60:])&0x80 != 0 {
		blocks |= uint64(le.Uint32(sb[0x150:])) << 32
	}
	if blocks < 2 || blocks > math.MaxUint64/blockSize {
		return 0, 0, os.ErrInvalid
	}
	return blocks * blockSize, blockSize, nil
}

var deviceNumbers = regexp.MustCompile(`^[1-9][0-9]*:[0-9]+$`)
var rootPartitionName = regexp.MustCompile(`^[a-zA-Z0-9_-]+2$`)

// OpenWrt 的挂载源可显示为 /dev/root. 以挂载的设备号定位实际分区.
func rootMount(root string) (majorMinor, source string, err error) {
	data, err := os.ReadFile(filepath.Join(root, "proc/self/mountinfo"))
	if err != nil {
		return "", "", err
	}
	writable := func(opts string) bool {
		options := strings.Split(opts, ",")
		return slices.Contains(options, "rw") && !slices.Contains(options, "ro")
	}
	for line := range strings.Lines(string(data)) {
		f := strings.Fields(line)
		if len(f) < 5 || f[4] != "/" {
			continue
		}
		i := slices.Index(f, "-")
		if majorMinor != "" || i < 6 || len(f) != i+4 || !deviceNumbers.MatchString(f[2]) ||
			f[3] != "/" || !writable(f[5]) || f[i+1] != "ext4" || !writable(f[i+3]) {
			return "", "", os.ErrInvalid
		}
		majorMinor, source = f[2], f[i+2]
	}
	if majorMinor == "" {
		return "", "", os.ErrInvalid
	}
	return majorMinor, source, nil
}

func (fs *rootFS) partitions(root, source string) error {
	dir, err := filepath.EvalSymlinks(filepath.Join(root, "sys/dev/block", fs.MajorMinor))
	if err != nil {
		return err
	}
	disk := filepath.Dir(dir)
	name := filepath.Base(dir)
	if !strings.HasPrefix(dir, filepath.Join(root, "sys/devices")+"/") ||
		filepath.Base(filepath.Dir(disk)) != "block" || !rootPartitionName.MatchString(name) {
		return os.ErrInvalid
	}
	fs.Device = "/dev/" + name
	if source != "/dev/root" && source != fs.Device {
		return os.ErrInvalid
	}
	// 只读同一磁盘下的 EFI 和根分区, 同时兼容 vda2 和 nvme0n1p2 等命名.
	prefix := strings.TrimSuffix(name, "2")
	if prefix != filepath.Base(disk) && prefix != filepath.Base(disk)+"p" {
		return os.ErrInvalid
	}
	efi := filepath.Join(disk, prefix+"1")
	if info, err := os.Lstat(efi); err != nil || !info.IsDir() {
		return os.ErrInvalid
	}
	read := func(path, key string) string {
		data, err := os.ReadFile(filepath.Join(path, key))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(data))
	}
	if read(dir, "dev") != fs.MajorMinor || read(dir, "partition") != "2" ||
		read(efi, "partition") != "1" || read(disk, "queue/logical_block_size") != "512" {
		return os.ErrInvalid
	}
	// sysfs 中这几项均为正整数. 缺失或溢出按无效几何信息处理.
	size := func(path, key string) uint64 {
		n, err := strconv.ParseUint(read(path, key), 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	fs.Start, fs.Sectors = size(dir, "start"), size(dir, "size")
	fs.EFIStart, fs.EFISectors = size(efi, "start"), size(efi, "size")
	total := size(disk, "size")
	if fs.EFIStart == 0 || fs.EFISectors == 0 || fs.EFIStart >= fs.Start || fs.EFISectors > fs.Start-fs.EFIStart ||
		fs.Sectors == 0 || fs.Start >= total || fs.Sectors > total-fs.Start || total > math.MaxInt64/512 {
		return os.ErrInvalid
	}
	return nil
}

func inspectRootFS(root string) (rootFS, error) {
	return inspectPartition(root, func(dir, part os.FileInfo, majorMinor string) bool {
		dev := uint64(part.Sys().(*syscall.Stat_t).Rdev)
		return part.Mode().Type() == os.ModeDevice && uint64(dir.Sys().(*syscall.Stat_t).Dev) == dev &&
			fmt.Sprintf("%d:%d", unix.Major(dev), unix.Minor(dev)) == majorMinor
	})
}

func inspectPartition(root string, matches func(os.FileInfo, os.FileInfo, string) bool) (rootFS, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return rootFS{}, err
	}
	id, source, err := rootMount(root)
	if err != nil {
		return rootFS{}, err
	}
	fs := rootFS{MajorMinor: id}
	if err := fs.partitions(root, source); err != nil {
		return rootFS{}, err
	}
	dir, err := os.Stat(root)
	if err != nil {
		return rootFS{}, err
	}
	// 使用打开后的设备号核对根挂载和 sysfs, 从同一个只读描述符读取超级块.
	f, err := os.OpenFile(filepath.Join(root, fs.Device), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return rootFS{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !matches(dir, info, id) {
		return rootFS{}, os.ErrInvalid
	}
	fs.Bytes, fs.BlockSize, err = readExt4(f)
	if err != nil || fs.Bytes > fs.Sectors*512 {
		return rootFS{}, os.ErrInvalid
	}
	return fs, nil
}
