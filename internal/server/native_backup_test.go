package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"capybara/internal/backup"
	"capybara/internal/openwrt"
)

func (*fakeRouter) FirmwareIdentity(context.Context) (openwrt.FirmwareIdentity, error) {
	panic("unexpected firmware identity query")
}
func (*fakeRouter) BackupFiles(context.Context) ([]string, error) {
	panic("unexpected file list query")
}
func (*fakeRouter) BackupOpenWrt(context.Context) ([]byte, error) { panic("unexpected native backup") }
func (*fakeRouter) RestoreOpenWrt(context.Context, []byte) error  { panic("unexpected native restore") }

const nativePath = sessionPath + "/openwrt-backup"
const nativeData = "config system\n\toption hostname 'private-name'\n"

type nativeRouter struct {
	*fakeRouter
	identity                                  openwrt.FirmwareIdentity
	files                                     []string
	source, restored                          []byte
	boardErr, filesErr, exportErr, restoreErr error
	queries, exports, restores                int
	onRestore                                 func()
}

func (r *nativeRouter) FirmwareIdentity(context.Context) (openwrt.FirmwareIdentity, error) {
	r.queries++
	return r.identity, r.boardErr
}
func (r *nativeRouter) BackupFiles(context.Context) ([]string, error) {
	return r.files, r.filesErr
}
func (r *nativeRouter) BackupOpenWrt(context.Context) ([]byte, error) {
	r.exports++
	return r.source, r.exportErr
}
func (r *nativeRouter) RestoreOpenWrt(_ context.Context, data []byte) error {
	r.restores++
	r.restored = data
	if r.onRestore != nil {
		r.onRestore()
	}
	return r.restoreErr
}

func nativeSource(t *testing.T, accessTable string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name, value string) {
		t.Helper()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(value))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, value); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/config/system", nativeData)
	if accessTable != "" {
		write(strings.TrimPrefix(openwrt.AccessTablePath, "/"), accessTable)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func nativeFixture(t *testing.T) (*nativeRouter, Handler, *http.Cookie) {
	t.Helper()
	r := &nativeRouter{
		fakeRouter: new(fakeRouter), source: nativeSource(t, ""), files: []string{"/etc/config/system"},
		identity: openwrt.FirmwareIdentity{Board: "glinet,gl-mt6000", Model: "GL.iNet GL-MT6000", Target: "mediatek/filogic", Version: "25.12.6"},
	}
	h := New(r, fstest.MapFS{}, openDatabase(t, filepath.Join(t.TempDir(), "data", "test.db")))
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	return r, h, c
}

func nativeRequest(h http.Handler, c *http.Cookie, method string, data []byte, edit func(http.Header)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, nativePath, bytes.NewReader(data))
	req.Header.Set("X-Capybara-Request", "1")
	if method != "GET" {
		req.Header.Set("Content-Type", "application/gzip")
		req.Header.Set("Origin", "http://example.com")
	}
	if method == "PUT" {
		req.Header.Set("X-Capybara-Confirm", "restore-openwrt")
	}
	if c != nil {
		req.AddCookie(c)
	}
	if edit != nil {
		edit(req.Header)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestNativeBackupTransfer(t *testing.T) {
	r, h, c := nativeFixture(t)
	got := nativeRequest(h, c, "GET", nil, nil)
	if got.Code != 200 || got.Header().Get("Content-Type") != "application/gzip" || got.Header().Get("Content-Disposition") != `attachment; filename="openwrt.tar.gz"` || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("download: %d %v", got.Code, got.Header())
	}
	data := got.Body.Bytes()
	got = nativeRequest(h, c, "POST", data, nil)
	var summary backup.Summary
	if got.Code != 200 || got.Header().Get("Content-Type") != "application/json" || json.Unmarshal(got.Body.Bytes(), &summary) != nil || summary.Files != 1 || summary.FirmwareIdentity != r.identity || strings.Contains(got.Body.String(), "private-name") {
		t.Fatalf("preview: %d %s", got.Code, got.Body)
	}
	if r.restores != 0 || r.exports != 1 {
		t.Fatal("unexpected write or extra export during preview")
	}

	// 在实际恢复期间, 其他设置写入和备份操作应立即返回忙碌状态.
	r.onRestore = func() {
		assertBusy(t, h, c)
		if putHostname(h, c, newName, nil).Code != 503 || nativeRequest(h, c, "GET", nil, nil).Code != 503 {
			t.Error("overlapping migration")
		}
	}
	got = nativeRequest(h, c, "PUT", data, nil)
	if got.Code != 204 || got.Body.Len() != 0 || r.restores != 1 || r.exports != 1 || r.writes != 0 || bytes.Equal(data, r.restored) {
		t.Fatalf("restore: %d, calls %d, writes %d", got.Code, r.restores, r.writes)
	}
	// 交给 sysupgrade 的归档应只含重新打包的文件, gzip 中的跨设备标记已移除.
	gz, err := gzip.NewReader(bytes.NewReader(r.restored))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	file, err := tr.Next()
	if err != nil || gz.Comment != "" || file.Name != "etc/config/system" || file.Mode != 0600 || file.Typeflag != tar.TypeReg {
		t.Fatalf("restored file: %+v, %v", file, err)
	}
	content, err := io.ReadAll(tr)
	if err != nil || string(content) != nativeData {
		t.Fatal("wrong restored content")
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("unexpected extra file: %v", err)
	}
}

func TestNativeAccessAssetRestore(t *testing.T) {
	r, h, c := nativeFixture(t)
	r.source = nativeSource(t, "chain capybara_access { counter drop; }\n")
	r.files = append(r.files, openwrt.AccessTablePath)
	res := nativeRequest(h, c, "GET", nil, nil)
	if res.Code != 200 {
		t.Fatalf("export access table: %d", res.Code)
	}
	// 新设备只有系统配置文件. 预览和恢复都应接受已验证的受管文件.
	r.files = []string{"/etc/config/system"}
	data := res.Body.Bytes()
	if preview := nativeRequest(h, c, "POST", data, nil); preview.Code != 200 || r.restores != 0 {
		t.Fatalf("preview: %d, restores %d", preview.Code, r.restores)
	}
	if restore := nativeRequest(h, c, "PUT", data, nil); restore.Code != 204 || r.restores != 1 {
		t.Fatalf("apply: %d, restores %d", restore.Code, r.restores)
	}
}

func TestNativeBackupAuthorization(t *testing.T) {
	r, h, c := nativeFixture(t)
	for _, method := range []string{"GET", "POST", "PUT"} {
		for _, tc := range []struct {
			cookie *http.Cookie
			edit   func(http.Header)
			want   int
		}{
			{nil, nil, 401}, {&http.Cookie{Name: c.Name, Value: "invalid"}, nil, 401},
			{c, func(h http.Header) { h.Del("X-Capybara-Request") }, 403},
			{c, func(h http.Header) { h.Set("Origin", "http://other.invalid") }, 403},
			{c, func(h http.Header) { h.Set("Sec-Fetch-Site", "cross-site") }, 403},
		} {
			if w := nativeRequest(h, tc.cookie, method, nil, tc.edit); w.Code != tc.want {
				t.Fatalf("%s: %d want %d", method, w.Code, tc.want)
			}
		}
	}
	for _, confirm := range []string{"", "yes"} {
		if w := nativeRequest(h, c, "PUT", r.source, func(h http.Header) { h.Set("X-Capybara-Confirm", confirm) }); w.Code != 403 {
			t.Fatal("confirmation required")
		}
	}
	if w := nativeRequest(h, c, "DELETE", nil, nil); w.Code != 405 || w.Header().Get("Allow") != "GET, POST, PUT" {
		t.Fatal("allowed methods")
	}
	r.version[0]++
	if w := nativeRequest(h, c, "GET", nil, nil); w.Code != 401 || r.queries != 0 || r.exports != 0 || r.restores != 0 {
		t.Fatal("unauthorized native operation")
	}
}

func TestNativeBackupInvalid(t *testing.T) {
	r, h, c := nativeFixture(t)
	data := nativeRequest(h, c, "GET", nil, nil).Body.Bytes()
	if len(data) == 0 {
		t.Fatal("empty export")
	}
	id := r.identity
	for _, method := range []string{"POST", "PUT"} {
		for _, raw := range [][]byte{nil, []byte("invalid"), r.source, data[:len(data)-1]} {
			if w := nativeRequest(h, c, method, raw, nil); w.Code != 400 {
				t.Fatalf("%s malformed: %d", method, w.Code)
			}
		}
		if w := nativeRequest(h, c, method, data, func(h http.Header) { h.Set("Content-Type", "application/json") }); w.Code != 415 {
			t.Fatalf("%s media type: %d", method, w.Code)
		}
		for _, change := range []func(*openwrt.FirmwareIdentity){
			func(id *openwrt.FirmwareIdentity) { id.Board = "other" },
			func(id *openwrt.FirmwareIdentity) { id.Target = "x86/64" },
			func(id *openwrt.FirmwareIdentity) { id.Version = "24.10.2" },
		} {
			change(&r.identity)
			if w := nativeRequest(h, c, method, data, nil); w.Code != 409 {
				t.Fatalf("%s incompatible: %d", method, w.Code)
			}
			r.identity = id
		}
	}
	// 预览后文件清单可能改变, PUT 必须以当前系统为准再次校验.
	if got := nativeRequest(h, c, "POST", data, nil); got.Code != 200 {
		t.Fatal("preview failed")
	}
	r.files = []string{"/etc/config/network"}
	if got := nativeRequest(h, c, "PUT", data, nil); got.Code != 409 || r.restores != 0 {
		t.Fatalf("changed file list: %d, restores %d", got.Code, r.restores)
	}
}

func TestNativeBackupFailures(t *testing.T) {
	r, h, c := nativeFixture(t)
	data := nativeRequest(h, c, "GET", nil, nil).Body.Bytes()
	fail := errors.New("private diagnostics")
	check := func(method string, want int) {
		t.Helper()
		w := nativeRequest(h, c, method, data, nil)
		if w.Code != want || w.Body.Len() != 0 {
			t.Fatalf("%s: %d size %d", method, w.Code, w.Body.Len())
		}
	}
	for _, field := range []*error{&r.boardErr, &r.filesErr, &r.exportErr} {
		*field = fail
		check("GET", 503)
		*field = nil
	}
	r.source = []byte("malformed archive")
	check("GET", 503)
	r.source = make([]byte, backup.MaxBytes+1)
	check("GET", 413)
	r.restoreErr = fail
	check("PUT", 500)
	if r.restores != 1 {
		t.Fatalf("restore calls: %d", r.restores)
	}
}

func TestReadNativeBackupLimit(t *testing.T) {
	r := httptest.NewRequest("PUT", nativePath, strings.NewReader("1234"))
	r.Header.Set("Content-Type", "application/gzip")
	r.ContentLength = -1
	w := httptest.NewRecorder()
	if data, ok := readBackup(w, r, "application/gzip", 3); ok || data != nil || w.Code != 413 {
		t.Fatalf("limit: %d", w.Code)
	}
}
