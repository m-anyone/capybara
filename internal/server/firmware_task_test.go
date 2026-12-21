package server

import (
	"errors"
	"strings"
	"testing"
	"time"

	"capybara/internal/rebootlock"
)

func TestFirmwareSetupAndRetry(t *testing.T) {
	f := newFirmware(t)
	f.client.device.NeedsSetup = true
	f.client.fail = "check"
	s := f.run("check", f.read("idle"), "failed")
	f.client.fail = "setup"
	s = f.run("check", s, "available")
	f.post("download", s, 412)
	// 另一端刚装好升级工具. 旧确认失效后重新检查, 保留当前软件包.
	f.client.device.NeedsSetup = false
	f.post("setup", s, 412)
	if len(f.client.calls) != 2 {
		t.Fatal(f.client.calls)
	}
	f.client.device.NeedsSetup = true
	s = f.run("check", f.read("idle"), "available")
	s = f.run("setup", s, "failed")
	f.client.fail = ""
	s = f.run("check", s, "available")
	s = f.run("setup", s, "available")
	if s.NeedsSetup || s.Latest != f.client.newest || strings.Join(f.client.calls, ",") != "check,check,check,setup,check,setup" {
		t.Fatal(s, f.client.calls)
	}
	f.post("setup", s, 412)
	for _, fail := range []string{"download", "mismatch"} {
		f.client.fail = fail
		s = f.run("download", s, "failed")
		f.post("install", s, 412)
		s = f.run("check", s, "available")
	}
	f.client.fail = "install"
	s = f.run("download", s, "ready")
	s = f.run("install", s, "failed")
	f.post("install", s, 412)
	if f.client.discarded != 2 {
		t.Fatal("failed images retained", f.client.discarded)
	}
	f.client.fail = ""
	s = f.run("check", s, "available")
	s = f.run("download", s, "ready")
	f.run("install", s, "installing")
}

func TestFirmwareTwoSessions(t *testing.T) {
	f := newFirmware(t)
	first := f.cookie
	s := f.run("check", f.read("idle"), "available")
	old := f.run("download", s, "ready")
	if old.Size != 240 {
		t.Fatal(old)
	}
	// 另一浏览器重新下载了同一版本, 之前打开的弹窗必须重新核对.
	f.cookie = request(f, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	s = f.run("check", f.read("ready"), "available")
	s = f.run("download", s, "ready")
	if f.client.discarded != 1 || old.Revision == s.Revision || old.Latest != s.Latest {
		t.Fatal(old, s, f.client.discarded)
	}
	f.cookie = first
	f.post("install", old, 412)
	// 软件包清单变化后再确认应重新构建, 读取状态时保留已下载文件.
	f.client.device.Identity = "other-package-set"
	f.post("install", s, 412)
	s = f.read("idle")
	if f.client.discarded != 1 || len(f.client.calls) != 4 {
		t.Fatal(f.client)
	}
	s = f.run("check", s, "available")
	s = f.run("download", s, "ready")
	if w := putHostname(f, f.cookie, newName, nil); w.Code != 200 {
		t.Fatal("unrelated hostname change blocked", w.Code)
	}
	f.run("install", s, "installing")
	f.post("install", s, 423)
	f.post("check", s, 423)
	assertBusy(t, f, f.cookie)
	if file, err := rebootlock.Activity(activityPath); err == nil {
		file.Close()
		t.Fatal("another process started changes during install")
	}
	f.WaitForSetup()
	if f.client.discarded != 2 || strings.Join(f.client.calls, ",") != "check,download,check,download,check,download,install" {
		t.Fatal("installation handoff", f.client)
	}
}

func TestFirmwareInstallPending(t *testing.T) {
	f := newFirmware(t)
	s := f.run("check", f.read("idle"), "available")
	s = f.run("download", s, "ready")
	f.updateBlocked.Store(true)
	if w := f.post("install", s, 423); w.Header().Get("X-Capybara-Firmware-Pending") != "recovery" {
		t.Fatal("missing recovery notice")
	}
	f.updateBlocked.Store(false)
	f.updates.status.State = "ready"
	if w := f.post("install", s, 423); w.Header().Get("X-Capybara-Firmware-Pending") != "update" {
		t.Fatal("missing service update notice")
	}
	f.updates.status.State = "idle"
	file, err := rebootlock.Activity(activityPath)
	if err != nil {
		t.Fatal(err)
	}
	f.post("install", s, 423)
	file.Close()
	f.activity.RLock()
	f.post("install", s, 423)
	f.activity.RUnlock()
	if f.read("ready") != s || len(f.client.calls) != 2 {
		t.Fatal("pending tasks changed installation")
	}
	f.run("install", s, "installing")
}

func TestFirmwareDownloadLockAndStop(t *testing.T) {
	for _, stop := range []bool{true, false} {
		f := newFirmware(t)
		f.client.started = make(chan struct{})
		f.client.resume = make(chan struct{})
		s := f.run("check", f.read("idle"), "available")
		f.post("download", s, 202)
		select {
		case <-f.client.started:
		case <-time.After(2 * time.Second):
			t.Fatal("download never started")
		}
		if got := f.read("downloading"); got.Size != 0 || got.QueueAhead == nil || *got.QueueAhead != 12 || got.Latest != s.Latest {
			t.Fatal(got)
		}
		f.post("check", s, 423)
		f.post("download", s, 423)
		f.post("install", s, 423)
		assertBusy(t, f, f.cookie)
		if w := setupRequest(f, f.cookie, "POST", setupBody, nil); w.Code != 503 {
			t.Fatal("package setup during build", w.Code)
		}
		if w := putHostname(f, f.cookie, newName, nil); w.Code != 200 {
			t.Fatal("unrelated changes blocked", w.Code)
		}
		if !stop {
			f.firmware.mu.Lock()
			done := f.firmware.done
			f.firmware.mu.Unlock()
			close(f.client.resume)
			<-done
			if got := f.read("ready"); got.QueueAhead != nil || got.Size != 240 {
				t.Fatal(got)
			}
		}
		f.WaitForSetup()
		f.post("download", s, 423)
		if len(f.client.calls) != 2 || stop && f.client.discarded != 0 || !stop && f.client.discarded != 1 {
			t.Fatal("unexpected cleanup", f.client)
		}
		if file, err := rebootlock.Reboot(activityPath); err != nil {
			t.Fatal(err)
		} else {
			file.Close()
		}
	}
}

func TestFirmwareRebootPending(t *testing.T) {
	f := newFirmware(t)
	s := f.run("check", f.read("idle"), "available")
	s = f.run("download", s, "ready")
	if err := rebootlock.Request(activityPath, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	f.post("install", s, 423)
	f.post("check", s, 423)
	if file, err := rebootlock.Reboot(activityPath); !errors.Is(err, rebootlock.ErrPending) {
		if file != nil {
			file.Close()
		}
		t.Fatal("pending reboot changed", err)
	}
	if f.read("ready") != s || len(f.client.calls) != 2 {
		t.Fatal("started firmware during reboot")
	}
}
