package openwrt

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// 每个受管网段只保存一次操作所需的标识和网络策略. 无线凭据始终由 UCI 管理.
type wifiJournal struct {
	Action string   `json:"action"`
	Name   string   `json:"name"`
	Zone   wifiZone `json:"zone"`
}

func (j wifiJournal) valid() bool {
	ip, err := netip.ParseAddr(j.Zone.Gateway)
	if (j.Action != "add" && j.Action != "delete") || !wifiManagedName.MatchString(j.Name) ||
		err != nil || !ip.Is4() || !ip.IsPrivate() {
		return false
	}
	ports := j.Zone.Ports
	if ports == "" || ports == "80 443" {
		return true
	}
	port, err := strconv.Atoi(strings.TrimPrefix(ports, "80 443 "))
	return err == nil && managementPorts(port) == ports
}

func syncWiFiDir(path string) error {
	d, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// 首次创建时逐级同步目录项, 让操作记录先于任何 UCI 变更落盘.
func (c *Client) wifiJournalDir(create bool) (string, error) {
	dir := c.wifiRoot
	for _, part := range []string{"/etc", "capybara", "wifi-pending"} {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if create && os.IsNotExist(err) {
			if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
			if err = syncWiFiDir(filepath.Dir(dir)); err != nil {
				return "", err
			}
			info, err = os.Lstat(dir)
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) ||
			info.Mode().Perm()&0022 != 0 || part != "/etc" && info.Mode().Perm() != 0700 {
			return "", os.ErrPermission
		}
	}
	return dir, nil
}

func (c *Client) saveWiFiJournal(j wifiJournal) error {
	if !j.valid() {
		return os.ErrInvalid
	}
	dir, err := c.wifiJournalDir(true)
	if err != nil {
		return err
	}
	// 同目录私有文件完成同步后原子发布. 同名记录留给上一次操作继续恢复.
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, j.Name+".json")
	if err := installManagedFile(path, string(data)); err != nil {
		return err
	}
	// 发布后立即按重启时的规则复查文件内容、属主和链接数量.
	if saved, err := readWiFiJournal(path); err != nil {
		return err
	} else if saved != j {
		return ErrWiFiConflict
	}
	return syncWiFiDir(dir)
}

func openWiFiFile(path string, private bool) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		st := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) ||
			info.Mode().Perm()&0022 != 0 || private && info.Mode() != 0600 {
			err = os.ErrPermission
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func readWiFiJournal(path string) (wifiJournal, error) {
	var j wifiJournal
	f, err := openWiFiFile(path, true)
	if err != nil {
		return j, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil {
		return j, err
	}
	if json.Unmarshal(data, &j) != nil || !j.valid() || filepath.Base(path) != j.Name+".json" {
		return wifiJournal{}, os.ErrInvalid
	}
	// 逐字节核对本程序生成的格式, 识别缺失字段、重复键和外部编辑.
	want, err := json.Marshal(j)
	if err != nil || !bytes.Equal(data, want) {
		return wifiJournal{}, os.ErrInvalid
	}
	return j, nil
}

// 逐个网段检查, 个别记录损坏时仍返回其余可恢复的操作.
func (c *Client) wifiJournals() ([]wifiJournal, error) {
	dir, err := c.wifiJournalDir(false)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	var journals []wifiJournal
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		if !wifiManagedName.MatchString(name) {
			err = os.ErrInvalid
			continue
		}
		j, readErr := readWiFiJournal(filepath.Join(dir, e.Name()))
		if readErr != nil {
			err = readErr
			continue
		}
		journals = append(journals, j)
	}
	return journals, err
}

func (c *Client) clearWiFiJournal(j wifiJournal) error {
	if !j.valid() {
		return os.ErrInvalid
	}
	dir, err := c.wifiJournalDir(false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	path := filepath.Join(dir, j.Name+".json")
	current, err := readWiFiJournal(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if current != j {
			return ErrWiFiConflict
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return syncWiFiDir(dir)
}

// 对 UCI 提交后的正式文件和目录分别同步, 保证各阶段的持久化顺序.
func (c *Client) syncWiFiConfig(packages ...string) error {
	dir := filepath.Join(c.wifiRoot, "/etc/config")
	for _, pkg := range packages {
		switch pkg {
		case "network", "dhcp", "firewall", "wireless":
		default:
			return os.ErrInvalid
		}
		f, err := openWiFiFile(filepath.Join(dir, pkg), false)
		if err != nil {
			return err
		}
		if err := errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	return syncWiFiDir(dir)
}
