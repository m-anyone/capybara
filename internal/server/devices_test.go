package server

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/openwrt"
)

func (r *fakeRouter) Devices(context.Context) ([]openwrt.Device, error) {
	r.reads++
	return r.devices, r.failure
}

func (r *fakeRouter) DeviceInventory(ctx context.Context) (openwrt.DeviceInventory, error) {
	online, err := r.Devices(ctx)
	config := map[string]openwrt.Device{}
	for mac, name := range r.deviceNames {
		if name != "" {
			config[mac] = openwrt.Device{MAC: mac, Hostname: name}
		}
	}
	for mac, ip := range r.deviceIPs {
		if ip != "" {
			d := config[mac]
			d.MAC, d.FixedIP = mac, ip
			config[mac] = d
		}
	}
	for _, b := range r.blocked {
		d := config[b.MAC]
		d.MAC, d.Blocked = b.MAC, true
		config[b.MAC] = d
	}
	inventory := openwrt.DeviceInventory{Online: online, Zone: r.zone}
	for _, d := range config {
		inventory.Configured = append(inventory.Configured, d)
	}
	return inventory, err
}

const devicesPath = sessionPath + "/devices"

func TestDevicesReadOnly(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	if w := settingRequest(h, nil, devicesPath, "GET", "", nil); w.Code != 401 || r.reads != 0 {
		t.Fatalf("anonymous: %d, reads=%d", w.Code, r.reads)
	}
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	r.reads = 0
	// 旧页面提交备注时和其他写操作一样得到只读方法提示.
	const legacy = `{"mac":"02:ab:cd:ef:12:34","note":"书房","expectedNote":""}`
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		w := settingRequest(h, c, devicesPath, method, legacy, nil)
		if w.Code != 405 || w.Header().Get("Allow") != "GET" || r.writes != 0 || r.reads != 0 {
			t.Fatalf("%s: %d, allow=%q, reads=%d, writes=%d", method, w.Code, w.Header().Get("Allow"), r.reads, r.writes)
		}
	}
	r.version[0]++
	if w := settingRequest(h, c, devicesPath, "GET", "", nil); w.Code != 401 || r.reads != 0 {
		t.Fatalf("stale credentials: %d, reads=%d", w.Code, r.reads)
	}
}

func TestDevices(t *testing.T) {
	r := &fakeRouter{}
	h := newHandler(t, r)
	c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
	w := settingRequest(h, c, devicesPath, "GET", "", nil)
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"devices":[]}` {
		t.Fatalf("offline: %d %s", w.Code, w.Body)
	}
	signal, seconds := -42, uint64(0)
	phone := openwrt.Device{
		MAC: "02:ab:cd:ef:12:34", Hostname: "phone", Addresses: []string{"192.168.1.2"}, FixedIP: "192.168.1.20",
		Connection: "wifi", Interface: "wlan0", SSID: "home", Band: "5g", Signal: &signal, ConnectedSeconds: &seconds,
	}
	r.devices = []openwrt.Device{phone, {MAC: "02:ab:cd:ef:12:35", Connection: "wired"}}
	w = settingRequest(h, c, devicesPath, "GET", "", nil)
	var got struct {
		Devices []openwrt.Device `json:"devices"`
	}
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" ||
		json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Devices) != 2 {
		t.Fatalf("devices: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	phone.Online, phone.LastSeen = true, got.Devices[0].LastSeen
	if phone.LastSeen <= 0 || !reflect.DeepEqual(got.Devices[0], phone) || got.Devices[1].Addresses == nil ||
		strings.Contains(body, `"note":`) || !strings.Contains(body, `"signal":null`) || !strings.Contains(body, `"connectedSeconds":null`) {
		t.Fatal(body)
	}
	r.failure = errors.New("device list unavailable")
	if w := settingRequest(h, c, devicesPath, "GET", "", nil); w.Code != 503 {
		t.Fatalf("backend: %d", w.Code)
	}
}
