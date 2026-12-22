package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type image struct {
	Settings []byte `json:"settings"`
	Template []byte `json:"template"`
}

// 安装, 重载或卸载都先记录原值和目标值. 只有应用并确认后才进入清理阶段.
type transaction struct {
	Before    image  `json:"before"`
	After     image  `json:"after"`
	Preparing string `json:"preparing,omitempty"`
	Committed bool   `json:"committed"`
}

func digestOf(data []byte) string {
	if data == nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func (m *Manager) snapshot(c Config, settings []byte) (image, error) {
	tmpl, err := readFile(m.path(templateFile))
	if err != nil {
		return image{}, err
	}
	if digestOf(tmpl) != c.Template {
		return image{}, ErrConflict
	}
	return image{settings, tmpl}, nil
}

func render(c Config) (image, error) {
	var img image
	if c.Version != "" {
		t, err := buildConfig(c)
		if err != nil || len(t) > maxConfig {
			return img, ErrInvalid
		}
		img.Template = t
	}
	c.Template = digestOf(img.Template)
	data, err := json.Marshal(c)
	if err != nil || len(data) > maxConfig {
		return img, ErrInvalid
	}
	img.Settings = data
	return img, nil
}

func (m *Manager) saveTransaction(tx transaction, create bool) error {
	data, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	return atomicWrite(m.path(journalFile), data, create)
}

func (m *Manager) commit(ctx context.Context, before image, c Config, prepare func(string) error, progress func(Progress)) error {
	after, err := render(c)
	if err != nil {
		return err
	}
	if err := directory(m.root); err != nil {
		return err
	}
	// 下载暂存文件及启用依赖前写入日志, 断电后只撤销自己的中间文件.
	tx := transaction{Before: before, After: after}
	if prepare != nil {
		tx.Preparing = randomHex(32)
	}
	if err := m.saveTransaction(tx, true); err != nil {
		return err
	}
	if prepare != nil {
		if err := prepare(m.stagingPath(tx)); err != nil {
			if cleanupErr := m.cancelPrepare(tx); cleanupErr != nil {
				return cleanupErr
			}
			return err
		}
		tx.Preparing = ""
		if err := m.saveTransaction(tx, false); err != nil {
			return err
		}
	}
	progress(Progress{Message: "正在应用并核对代理设置"})
	if err := m.activate(ctx, before, after); err != nil {
		// 恢复独立限时, 连接断开时仍尽量恢复原有服务.
		rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if rollbackErr := m.recoverLocked(rollback); rollbackErr != nil {
			return rollbackErr
		}
		return err
	}
	tx.Committed = true
	if err := m.saveTransaction(tx, false); err != nil {
		return err
	}
	return m.cleanup(tx.Before, tx.After)
}

func (m *Manager) stagingPath(tx transaction) string {
	return m.path(".kernel-" + tx.Preparing)
}
func (m *Manager) cancelPrepare(tx transaction) error {
	if !keyPattern.MatchString(tx.Preparing) {
		return ErrConflict
	}
	if err := discard(m.stagingPath(tx)); err != nil {
		return err
	}
	return m.cleanup(tx.After, tx.Before)
}

func (m *Manager) recoverLocked(ctx context.Context) error {
	data, err := readFile(m.path(journalFile))
	if err != nil || data == nil {
		return err
	}
	var tx transaction
	if decode(data, &tx) != nil || len(tx.After.Settings) == 0 {
		return ErrConflict
	}
	if tx.Preparing != "" {
		return m.cancelPrepare(tx)
	}
	if tx.Committed {
		return m.cleanup(tx.Before, tx.After)
	}
	if err := m.activate(ctx, tx.After, tx.Before); err != nil {
		return err
	}
	return m.cleanup(tx.After, tx.Before)
}

// 管理员修改任一受管文件时保留现场. 包括恢复再次断电后出现的两种中间状态.
func (m *Manager) verifyFiles(a, b image) error {
	for _, file := range []struct {
		name          string
		first, second []byte
	}{
		{configFile, a.Settings, b.Settings}, {templateFile, a.Template, b.Template},
	} {
		actual, err := readFile(m.path(file.name))
		if err != nil {
			return err
		}
		if !bytes.Equal(actual, file.first) && !bytes.Equal(actual, file.second) {
			return ErrConflict
		}
	}
	return nil
}

func replace(path string, data []byte) error {
	current, err := readFile(path)
	if err != nil || bytes.Equal(current, data) {
		return err
	}
	if data == nil {
		return discard(path)
	}
	return atomicWrite(path, data, current == nil)
}

func (m *Manager) activate(ctx context.Context, from, to image) error {
	old, err := loadConfig(from.Settings)
	if err != nil {
		return err
	}
	dst, err := loadConfig(to.Settings)
	if err != nil || dst.Template != digestOf(to.Template) {
		return ErrConflict
	}
	if err := m.verifyFiles(from, to); err != nil {
		return err
	}
	if dst.Version != "" {
		if err := m.switchBinary(old.Version, dst.Version); err != nil {
			return err
		}
		if err := directory(m.path("data")); err != nil {
			return err
		}
		if err := seedRules(m.path("data")); err != nil {
			return ErrStorage
		}
	}
	if err := replace(m.path(templateFile), to.Template); err != nil {
		return err
	}
	if err := replace(m.path(configFile), to.Settings); err != nil {
		return err
	}
	if old.Version != "" || dst.Version != "" {
		if err := m.apply(ctx, dst, dst.Version != ""); err != nil {
			return err
		}
		if dst.Enabled && !m.ready(ctx, dst) {
			return errors.New("Mihomo 启动核验失败, 请检查端口和配置")
		}
		if dst.Version == "" {
			if err := m.switchBinary(old.Version, ""); err != nil {
				return err
			}
		}
	}
	return m.verifyFiles(to, to)
}

func (m *Manager) switchBinary(from, to string) error {
	active := m.path("mihomo")
	info, err := os.Lstat(active)
	if err == nil {
		if !info.Mode().IsRegular() {
			return ErrConflict
		}
		if to != "" {
			if stat, err := os.Lstat(m.versionPath(to)); err == nil && os.SameFile(info, stat) {
				return m.verifyActive(active, to)
			}
		}
		if from == "" || verifyBinary(active, from) != nil {
			return ErrConflict
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if to == "" {
		return discard(active)
	}
	if err := verifyBinary(m.versionPath(to), to); err != nil {
		return errors.New("请重新安装校验通过的 Mihomo 内核")
	}
	// 活动入口与各版本共享 inode, 切换期间旧进程仍持有原文件.
	temp := m.path(".link-" + randomHex(8))
	if os.Link(m.versionPath(to), temp) != nil {
		return ErrStorage
	}
	defer os.Remove(temp)
	if os.Rename(temp, active) != nil || syncDir(m.root) != nil {
		return ErrStorage
	}
	return nil
}

func (m *Manager) cleanup(old, keep image) error {
	if err := m.verifyFiles(keep, keep); err != nil {
		return err
	}
	from, err := loadConfig(old.Settings)
	if err != nil {
		return err
	}
	to, err := loadConfig(keep.Settings)
	if err != nil {
		return err
	}
	for _, v := range []string{from.Version, from.Previous} {
		if v == "" || v == to.Version || v == to.Previous {
			continue
		}
		path := m.versionPath(v)
		if err := verifyBinary(path, v); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := discard(path); err != nil {
			return err
		}
	}
	for _, sub := range from.Subscriptions {
		i := to.subscription(sub.ID)
		if to.Version != "" && i >= 0 && to.Subscriptions[i].URL == sub.URL {
			continue
		}
		path := filepath.Join(m.path("data"), providerPath(sub))
		if err := discard(path); err != nil {
			return err
		}
	}
	return discard(m.path(journalFile))
}
