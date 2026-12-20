package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

const configPath = sessionPath + "/config"

func configRequest(h http.Handler, c *http.Cookie, method, body string, edit func(http.Header)) *httptest.ResponseRecorder {
	return settingRequest(h, c, configPath, method, body, func(header http.Header) {
		if method == "POST" {
			header.Set("Origin", "http://example.com")
			header.Set("X-Capybara-Request", "1")
			header.Set("Content-Type", "application/json")
		}
		if edit != nil {
			edit(header)
		}
	})
}

func TestConfigBackupLifecycle(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	// 设备列表为空时保存备注, 验证迁移包含离线设备且只携带配置字段.
	const note = `{"mac":"02:00:00:00:00:01","note":"离线设备","expectedNote":""}`
	if w := settingRequest(h, c, devicesPath, "PUT", note, nil); w.Code != 200 {
		t.Fatal(w.Code)
	}
	export := func() backupConfig {
		t.Helper()
		w := configRequest(h, c, "GET", "", nil)
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
			w.Header().Get("Content-Disposition") != `attachment; filename="capybara.json"` ||
			w.Header().Get("Cache-Control") != "no-store" || !hasRenewedSession(w, c) {
			t.Fatalf("invalid export response: %d", w.Code)
		}
		cfg, err := parseBackup(w.Body.Bytes())
		if err != nil || strings.Contains(w.Body.String(), c.Value) || strings.Contains(w.Body.String(), "correct") {
			t.Fatal("invalid export or leaked credentials")
		}
		return cfg
	}
	before := export()
	if before.App.Port != store.DefaultPort {
		t.Fatalf("export port: %d", before.App.Port)
	}
	if len(before.App.DeviceNotes) != 1 || before.App.DeviceNotes[0].Note != "离线设备" || before.Hosts == nil {
		t.Fatal("missing offline note or empty host list")
	}

	body := strings.Replace(backupV1, "259200", "3600", 1)
	w := configRequest(h, c, "POST", body, nil)
	var got configPreview
	want := configPreview{
		Hostname: "Office-Router", Timezone: "Asia/Shanghai", Hosts: 1, DeviceNotes: 1, SessionTTLSeconds: 3600,
		Port: store.DefaultPort, RebootPlan: store.RebootPlan{Enabled: false, Time: "04:00", Days: []int{1, 7}},
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want.Revision = got.Revision
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
		!openwrt.ValidRevision(got.Revision) || !reflect.DeepEqual(got, want) || strings.Contains(w.Body.String(), `"maxSessions":`) ||
		r.writes != 0 || !reflect.DeepEqual(export(), before) {
		t.Fatalf("preview: %d, %+v", w.Code, got)
	}
	withPort := strings.Replace(body, `"port":8080`, `"port":9000`, 1)
	w = configRequest(h, c, "POST", withPort, nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Port != 9000 || !reflect.DeepEqual(export(), before) {
		t.Fatalf("port preview: %d, %+v", w.Code, got)
	}
	next, err := parseBackup([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	// 首次导入更新四个系统设置, 重复导入跳过已生效的变更.
	for range 2 {
		w = confirmedImport(t, h, c, body)
		if w.Code != 204 || w.Body.Len() != 0 || r.writes != 4 || !reflect.DeepEqual(export(), next) {
			t.Fatalf("import: %d, writes=%d", w.Code, r.writes)
		}
	}
	// 备份中的闲置超时应用于新会话, 当前登录的有效期保持原值.
	login := request(h, "POST", valid, nil, "http://example.com")
	if cookies := login.Result().Cookies(); login.Code != 200 || len(cookies) != 1 || cookies[0].MaxAge != 3600 {
		t.Fatalf("second login after import: HTTP %d", login.Code)
	}
	if w := request(h, "GET", "", c, ""); w.Code != 200 || !hasRenewedSession(w, c) {
		t.Fatalf("original session after import: HTTP %d", w.Code)
	}
}

func TestConfigTransferRoutes(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	// 模拟已登录的旧版页面. 原生归档请求应走普通 404, JSON 接口只接收应用配置.
	archive := func(header http.Header) {
		header.Set("Origin", "http://example.com")
		header.Set("X-Capybara-Request", "1")
		header.Set("X-Capybara-Confirm", "restore-openwrt")
		header.Set("Content-Type", "application/gzip")
	}
	for _, method := range []string{"GET", "POST", "PUT"} {
		w := settingRequest(h, c, sessionPath+"/openwrt-backup", method, "", archive)
		if w.Code != http.StatusNotFound || w.Header().Get("Content-Disposition") != "" {
			t.Fatalf("%s obsolete route: %d", method, w.Code)
		}
	}
	for _, method := range []string{"POST", "PUT"} {
		if w := configRequest(h, c, method, backupV1, archive); w.Code != http.StatusUnsupportedMediaType || r.writes != 0 {
			t.Fatalf("%s archive: %d, writes=%d", method, w.Code, r.writes)
		}
	}
}

func TestConfigBackupErrors(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	crossOrigin := func(h http.Header) { h.Set("Origin", "http://other.invalid") }
	for _, method := range []string{"GET", "POST", "PUT"} {
		if configRequest(h, nil, method, backupV1, nil).Code != 401 || configRequest(h, c, method, backupV1, crossOrigin).Code != 403 {
			t.Fatalf("%s: authorization", method)
		}
	}
	for _, tc := range []struct {
		method, body string
		edit         func(http.Header)
		want         int
	}{
		{"DELETE", "", nil, 405},
		{"POST", backupV1, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
		{"PUT", backupV1, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
		{"POST", backupV1, func(h http.Header) { h.Set("Content-Type", "text/plain") }, 415},
		{"PUT", "", nil, 400},
		{"POST", backupV1 + "{}", nil, 400},
		{"POST", strings.Replace(backupV1, `"port":8080,`, "", 1), nil, 400},
		{"POST", strings.Replace(backupV1, `"port"`, `"maxSessions":64,"port"`, 1), nil, 400},
		{"PUT", strings.Repeat(" ", maxBackupBytes+1), nil, 413},
		{"PUT", strings.Replace(backupV1, "Asia/Shanghai", "Asia/Tokyo", 1), withPreview(strings.Repeat("a", 32)), 422},
	} {
		if w := configRequest(h, c, tc.method, tc.body, tc.edit); w.Code != tc.want || r.writes != 0 {
			t.Fatalf("%s: %d, want %d, writes=%d", tc.method, w.Code, tc.want, r.writes)
		}
	}
	r.writeErr = openwrt.ErrHostConflict
	if w := confirmedImport(t, h, c, backupV1); w.Code != 409 || r.writes != 1 {
		t.Fatalf("DNS conflict: %d, writes=%d", w.Code, r.writes)
	}
	r.zoneErr = errors.New("unavailable")
	if w := configRequest(h, c, "GET", "", nil); w.Code != 503 {
		t.Fatal(w.Code)
	}
}

type failingZoneRouter struct {
	*fakeRouter
	failRollback bool
}

func (r *failingZoneRouter) ReplaceImportTimezone(ctx context.Context, expected, next string, rollback bool) error {
	if next == r.zone {
		return nil
	}
	return errors.New("zone write failed")
}

func (r *failingZoneRouter) ReplaceImportHostname(ctx context.Context, expected, next openwrt.HostnameState, rollback bool) error {
	if r.failRollback && rollback {
		return errors.New("hostname rollback failed")
	}
	return r.fakeRouter.ReplaceImportHostname(ctx, expected, next, rollback)
}

func TestConfigBackupRollback(t *testing.T) {
	for _, tc := range []struct {
		failRollback bool
		live, saved  string
	}{{false, "before", "saved"}, {true, "Office-Router", "Office-Router"}} {
		old := []openwrt.Host{{Name: "old.lan", IP: "192.168.1.1"}}
		saved := "saved"
		r := &fakeRouter{hostname: "before", configuredHostname: &saved, zone: "UTC", hosts: old}
		h := newHandler(t, r).(*api)
		defer h.WaitForSetup()
		h.router = &failingZoneRouter{r, tc.failRollback}
		c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
		w := confirmedImport(t, h, c, backupV1)
		// 设备名回滚失败时仍应恢复主机记录, SQLite 维持导入前的配置.
		app, err := h.db.ExportConfig(t.Context())
		pending := w.Header().Get("X-Capybara-Import-Pending") == "1"
		if w.Code != 503 || pending != tc.failRollback || r.hostname != tc.live || r.hostnameState().Configured != tc.saved || r.zone != "UTC" ||
			!reflect.DeepEqual(r.hosts, old) || err != nil || len(app.DeviceNotes) != 0 {
			t.Fatalf("rollback: %d, names=%+v, hosts=%v, err=%v", w.Code, r.hostnameState(), r.hosts, err)
		}
	}
}

func TestConfigBackupStorageFailure(t *testing.T) {
	r := &fakeRouter{hostname: "before", zone: "UTC"}
	h := newHandler(t, r).(*api)
	ctx := t.Context()
	before, err := h.snapshot(ctx, r.zone)
	if err != nil {
		t.Fatal(err)
	}
	next, err := parseBackup([]byte(backupV1))
	if err != nil {
		t.Fatal(err)
	}
	// 快照读取后模拟数据库不可用, 验证恢复记录写入成功后才允许更改系统.
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.restoreConfig(ctx, before, before.backupConfig, httptest.NewRecorder(), 0); err != nil || r.writes != 0 {
		t.Fatalf("unchanged config: %v, writes=%d", err, r.writes)
	}
	if err := h.restoreConfig(ctx, before, next, httptest.NewRecorder(), 0); err == nil || errors.Is(err, errRollback) ||
		r.hostname != before.Hostname || r.zone != before.Timezone || len(r.hosts) != 0 || r.writes != 0 || r.plan.Time != "" {
		t.Fatalf("database failure: %v, writes=%d", err, r.writes)
	}
}

func TestConfigBackupLock(t *testing.T) {
	r := &fakeRouter{zone: "UTC"}
	h := newHandler(t, r).(*api)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	h.migration.Lock()
	defer h.migration.Unlock()
	if configRequest(h, c, "GET", "", nil).Code != 503 || configRequest(h, c, "PUT", backupV1, nil).Code != 503 ||
		settingRequest(h, c, hostsPath, "PUT", hostsBody, nil).Code != 503 || rebootRequest(h, c, nil).Code != http.StatusLocked ||
		settingRequest(h, c, hostsPath, "GET", "", nil).Code != 200 || r.writes != 0 {
		t.Fatal("migration must block concurrent transfers, writes and reboot while allowing reads")
	}
}
