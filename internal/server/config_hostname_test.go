package server

import (
	"encoding/json"
	"testing"

	"capybara/internal/openwrt"
)

func TestConfigBackupHostname(t *testing.T) {
	for _, tc := range []struct {
		name, live, saved, exported, target string
	}{
		{"live matches", "Office", "Old", "Old", "Office"},
		{"saved matches", "Temporary", "Office", "Office", "Office"},
		{"both differ", "Temporary", "Old", "Old", "Office"},
		{"unset", "Temporary", "", "OpenWrt", "OpenWrt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRouter{zone: "UTC", hostname: tc.live, configuredHostname: &tc.saved}
			before := r.hostnameState()
			h := newHandler(t, r)
			c := request(h, "POST", valid, nil, "http://example.com").Result().Cookies()[0]
			w := configRequest(h, c, "GET", "", nil)
			cfg, err := parseBackup(w.Body.Bytes())
			if w.Code != 200 || err != nil || cfg.Hostname != tc.exported {
				t.Fatalf("export: %d, hostname=%q, err=%v", w.Code, cfg.Hostname, err)
			}

			// 只替换备份中的设备名, 预览保留原值, 首次确认后两处都应生效.
			cfg.Hostname = tc.target
			body, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			w = configRequest(h, c, "POST", string(body), nil)
			var preview configPreview
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &preview) != nil ||
				preview.Hostname != tc.target || r.hostnameState() != before || r.writes != 0 {
				t.Fatalf("preview: %d, hostname=%q, state=%+v, writes=%d", w.Code, preview.Hostname, r.hostnameState(), r.writes)
			}
			want := openwrt.HostnameState{Hostname: tc.target, Configured: tc.target}
			for range 2 {
				w = configRequest(h, c, "PUT", string(body), nil)
				if w.Code != 204 || r.hostnameState() != want || r.writes != 1 {
					t.Fatalf("import: %d, state=%+v, writes=%d", w.Code, r.hostnameState(), r.writes)
				}
			}
		})
	}
}
