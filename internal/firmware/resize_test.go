package firmware

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func resizeFixture(t *testing.T, fail string) (*Client, Image) {
	t.Helper()
	c := New(nil)
	c.root = t.TempDir()
	for path, value := range map[string]string{
		"sbin/sysupgrade":         "COMMAND=/lib/upgrade/do_stage2\nSAVE_PARTITIONS=1",
		"lib/upgrade/common.sh":   "RAM_ROOT=/tmp/root",
		"lib/upgrade/stage2":      "switch_to_ramfs move $2/tmp /tmp /lib/upgrade/*.sh",
		"lib/upgrade/do_stage2":   "include /lib/upgrade\nplatform_do_upgrade \"$IMAGE\"\nplatform_copy_config",
		"lib/upgrade/platform.sh": "platform_do_upgrade() UPGRADE_OPT_SAVE_PARTITIONS platform_do_upgrade_efi_system_partition",
	} {
		name := filepath.Join(c.root, path)
		if os.MkdirAll(filepath.Dir(name), 0755) != nil || os.WriteFile(name, []byte(value), 0644) != nil {
			t.Fatal(path)
		}
	}
	executableFixture(t, c.root, "/usr/sbin/e2fsck")
	executableFixture(t, c.root, "/usr/sbin/resize2fs")
	if err := os.Mkdir(filepath.Join(c.root, "tmp"), 0755); err != nil {
		t.Fatal(err)
	}
	image, err := c.stage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Cleanup(image) })
	fs, raw := testCombined()
	fs.Device, fs.MajorMinor = "/dev/vda2", "254:2"
	// 目标比整个分区小一块, 确认只恢复实际使用过的大小.
	fs.Bytes -= fs.BlockSize
	image.device.root = fs
	if err := os.WriteFile(image.path, packCombined(t, raw), 0600); err != nil {
		t.Fatal(err)
	}
	c.run = func(cmd *exec.Cmd) error {
		switch filepath.Base(cmd.Path) {
		case "sh":
			for _, name := range []string{"e2fsck", "resize2fs"} {
				executableFixture(t, cmd.Dir, "usr/sbin/"+name)
			}
		case "resize2fs":
			if fail == "resize" {
				return os.ErrInvalid
			}
			if cmd.Args[2] != "31" || !strings.HasPrefix(cmd.Args[1], filepath.Dir(image.path)+"/root-") {
				t.Fatal(cmd.Args)
			}
			if fail == "size" {
				return nil
			}
			f, err := os.OpenFile(cmd.Args[1], os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			_, err = f.WriteAt(binary.LittleEndian.AppendUint32(nil, 31), 1028)
			return err
		case "e2fsck":
			if fail == cmd.Args[1] {
				return os.ErrInvalid
			}
		default:
			t.Fatal(cmd.Args)
		}
		return nil
	}
	return c, image
}

func TestResizeRehearsal(t *testing.T) {
	for _, fail := range []string{"-fp", "resize", "size", "-fn", "same", "layout", "success"} {
		t.Run(fail, func(t *testing.T) {
			c, image := resizeFixture(t, fail)
			want := error(errResizeCheck)
			switch fail {
			case "same":
				image.device.root.Bytes = 64 << 10
				c.run = func(*exec.Cmd) error { t.Fatal("unnecessary resize"); return nil }
				want = nil
			case "layout":
				if err := os.WriteFile(filepath.Join(c.root, "lib/upgrade/platform.sh"), nil, 0644); err != nil {
					t.Fatal(err)
				}
				want = errResizeLayout
			case "success":
				want = nil
			}
			plan, err := c.prepareResize(t.Context(), image)
			if err != want || (plan != nil) != (fail == "success") {
				t.Fatal(plan, err)
			}
			if files, _ := filepath.Glob(filepath.Join(filepath.Dir(image.path), "root-*.ext4")); len(files) > 0 {
				t.Fatal(files)
			}
		})
	}
}

func TestResizeHandoffAndRecovery(t *testing.T) {
	for _, state := range []string{"success", "interrupted", "tools", "existing", "symlink"} {
		t.Run(state, func(t *testing.T) {
			c, image := resizeFixture(t, "")
			var err error
			image.resize, err = c.prepareResize(t.Context(), image)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(image.path)
			_, dst := resizePaths(dir)
			switch state {
			case "tools":
				if err := os.WriteFile(filepath.Join(dir, "tools/usr/sbin/resize2fs"), nil, 0755); err != nil {
					t.Fatal(err)
				}
				if c.stageResize(image) != errResizeTools {
					t.Fatal("accepted changed tool")
				}
				return
			case "existing":
				executableFixture(t, c.root, strings.TrimPrefix(dst, c.root))
				if c.stageResize(image) != errStorage {
					t.Fatal("overwrote hook")
				}
				c.Cleanup(image)
				if _, err := os.Stat(dst); err != nil {
					t.Fatal(err)
				}
				return
			case "symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(c.root, "tmp/root")); err != nil {
					t.Fatal(err)
				}
				if c.stageResize(image) != errStorage {
					t.Fatal("followed link")
				}
				return
			}
			if err := c.stageResize(image); err != nil {
				t.Fatal(err)
			}
			reclaim(filepath.Dir(dir))
			data, err := os.ReadFile(dst)
			if err != nil || !strings.Contains(string(data), "cb_blocks=31\n") || !strings.Contains(string(data), "cb_dev=/dev/vda2\n") {
				t.Fatal(err)
			}
			if state == "interrupted" {
				image.lock.Close()
				reclaim(filepath.Dir(dir))
			} else {
				c.Cleanup(image)
			}
			if _, err := os.Lstat(dst); !os.IsNotExist(err) {
				t.Fatal("stale hook")
			}
		})
	}
}
