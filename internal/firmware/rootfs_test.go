package firmware

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ext4Sample(blocks uint64, shift uint32) []byte {
	buf := make([]byte, 2048)
	sb := buf[1024:]
	le := binary.LittleEndian
	le.PutUint16(sb[0x38:], 0xef53)
	le.PutUint32(sb[0x18:], shift)
	le.PutUint32(sb[0x04:], uint32(blocks))
	if blocks>>32 != 0 {
		le.PutUint32(sb[0x60:], 0x80)
		le.PutUint32(sb[0x150:], uint32(blocks>>32))
	}
	return buf
}

func TestReadExt4(t *testing.T) {
	for _, test := range []struct {
		blocks uint64
		shift  uint32
	}{{26624, 2}, {229307, 2}, {8192, 0}, {1<<32 + 17, 6}} {
		buf := ext4Sample(test.blocks, test.shift)
		size, block, err := readExt4(bytes.NewReader(buf))
		if err != nil || block != 1024<<test.shift || size != test.blocks*block {
			t.Fatal(size, block, err)
		}
	}
	plain := ext4Sample(8192, 2)
	plain[1024+0x150] = 1
	if size, _, err := readExt4(bytes.NewReader(plain)); err != nil || size != 8192*4096 {
		t.Fatal("unexpected high blocks", size, err)
	}
	for _, buf := range [][]byte{
		plain[:2047], make([]byte, 2048), ext4Sample(0, 2), ext4Sample(8192, 7), ext4Sample(1<<52, 2),
	} {
		if _, _, err := readExt4(bytes.NewReader(buf)); err == nil {
			t.Fatal("accepted invalid superblock")
		}
	}
}

const rootMountLine = "39 1 254:2 / / rw,noatime shared:1 - ext4 /dev/root rw\n"

// 构造 sysfs 和普通文件形式的分区镜像, 只替换宿主机的块设备节点校验.
func rootFSFixture(t *testing.T, disk, prefix string) (string, func(string, string)) {
	t.Helper()
	root := t.TempDir()
	write := func(path, value string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("proc/self/mountinfo", "40 39 0:3 / /proc rw - proc proc rw\n"+rootMountLine)
	dir := "devices/pci0/block/" + disk + "/"
	write("sys/"+dir+"size", "2097152\n")
	write("sys/"+dir+"queue/logical_block_size", "512\n")
	for path, value := range map[string]string{
		"1/partition": "1", "1/start": "512", "1/size": "262144",
		"2/partition": "2", "2/start": "262656", "2/size": "1834463", "2/dev": "254:2",
	} {
		write("sys/"+dir+prefix+path, value+"\n")
	}
	links := filepath.Join(root, "sys/dev/block")
	if err := os.MkdirAll(links, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../"+dir+prefix+"2", filepath.Join(links, "254:2")); err != nil {
		t.Fatal(err)
	}
	write("dev/"+prefix+"2", string(ext4Sample(229307, 2)))
	return root, write
}

func mockRootBlock(dir, file os.FileInfo, id string) bool {
	return dir.IsDir() && file.Mode().IsRegular() && id == "254:2"
}

func TestInspectRootFS(t *testing.T) {
	for disk, prefix := range map[string]string{"vda": "vda", "mmcblk0": "mmcblk0p", "nvme0n1": "nvme0n1p"} {
		root, write := rootFSFixture(t, disk, prefix)
		want := rootFS{Device: "/dev/" + prefix + "2", MajorMinor: "254:2",
			Start: 262656, Sectors: 1834463, EFIStart: 512, EFISectors: 262144,
			Bytes: 229307 * 4096, BlockSize: 4096}
		if got, err := inspectPartition(root, mockRootBlock); err != nil || got != want {
			t.Fatal(got, err)
		}
		// 原分区可能只用了部分空间, 直接从超级块读取真实容量.
		write("proc/self/mountinfo", strings.Replace(rootMountLine, "/dev/root", want.Device, 1))
		write(want.Device, string(ext4Sample(26624, 2)))
		want.Bytes = 104 << 20
		if got, err := inspectPartition(root, mockRootBlock); err != nil || got != want {
			t.Fatal(got, err)
		}
		if _, err := inspectRootFS(root); err == nil {
			t.Fatal("accepted regular file as real block device")
		}
	}
}

func TestInspectRootFSRejectsUnsafeLayout(t *testing.T) {
	const mount = "proc/self/mountinfo"
	const disk = "sys/devices/pci0/block/vda/"
	for path, invalid := range map[string][]string{
		mount: {"", "1 1 254:2 / /", rootMountLine + rootMountLine,
			strings.Replace(rootMountLine, "/dev/root", "/dev/sda2", 1),
			strings.Replace(rootMountLine, "ext4", "squashfs", 1),
			strings.Replace(rootMountLine, "254:2", "254:1", 1),
			strings.Replace(rootMountLine, "/ /", "/subtree /", 1),
			strings.Replace(rootMountLine, "rw,", "ro,", 1), strings.Replace(rootMountLine, "rw\n", "ro\n", 1)},
		disk + "vda2/dev": {"8:2"}, disk + "vda2/partition": {"3"},
		disk + "vda1/partition": {"0"}, disk + "vda1/start": {"0", "262656"},
		disk + "vda1/size":  {"262145", "18446744073709551615"},
		disk + "vda2/start": {"", "262655", "2097152"},
		disk + "vda2/size":  {"0", "-1", "1834497", "18446744073709551615", "bad"},
		disk + "size":       {"18446744073709551616"}, disk + "queue/logical_block_size": {"4096"},
		"dev/vda2": {string(ext4Sample(229308, 2)), "truncated"},
	} {
		for i, value := range invalid {
			root, write := rootFSFixture(t, "vda", "vda")
			write(path, value)
			if got, err := inspectPartition(root, mockRootBlock); err == nil || got != (rootFS{}) {
				t.Fatalf("%s case %d returned %+v, %v", path, i, got, err)
			}
		}
	}
}
