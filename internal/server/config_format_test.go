package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"capybara/internal/openwrt"
	"capybara/internal/store"
)

// 固定一份 v1 文件, 以便将来调整内部数据结构时验证兼容性.
const backupV1 = `{"format":"capybara","version":1,"hostname":"Office-Router","timezone":"Asia/Shanghai",
"hosts":[{"name":"Office.LAN.","ip":"2001:0db8::1"}],
"app":{"sessionTTLSeconds":259200,"maxSessions":64,"rebootPlan":{"enabled":false,"time":"04:00","days":[1,7]},
"deviceNotes":[{"mac":"02:AB:CD:EF:12:34","note":" 客厅 \ud83d\ude42 "}]}}`

func TestBackupFormatRoundTrip(t *testing.T) {
	want := backupConfig{
		Format: "capybara", Version: 1, Hostname: "Office-Router", Timezone: "Asia/Shanghai",
		Hosts: []openwrt.Host{{Name: "office.lan", IP: "2001:db8::1"}},
		App: store.Config{
			SessionTTLSeconds: 259200, MaxSessions: 64,
			RebootPlan:  store.RebootPlan{Enabled: false, Time: "04:00", Days: []int{1, 7}},
			DeviceNotes: []store.DeviceNote{{MAC: "02:ab:cd:ef:12:34", Note: "客厅 🙂"}},
		},
	}
	if got, err := parseBackup([]byte(backupV1)); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("v1: %+v, %v", got, err)
	}
	want.App.Port = 9090
	for _, zone := range []string{"UTC", "America/New York", "Etc/GMT+5"} {
		want.Timezone = zone
		want.App.RebootPlan.Enabled = true
		want.Hosts = []openwrt.Host{}
		want.App.DeviceNotes = []store.DeviceNote{}
		data, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := parseBackup(data); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("round trip: %+v, %v", got, err)
		}
	}
}

func TestBackupFormatRequiredFields(t *testing.T) {
	var obj map[string]any
	if err := json.Unmarshal([]byte(backupV1), &obj); err != nil {
		t.Fatal(err)
	}
	app := obj["app"].(map[string]any)
	for _, fields := range []map[string]any{
		obj, app, app["rebootPlan"].(map[string]any),
		obj["hosts"].([]any)[0].(map[string]any), app["deviceNotes"].([]any)[0].(map[string]any),
	} {
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		reject := func(change string) {
			t.Helper()
			data, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parseBackup(data); err == nil {
				t.Errorf("accepted %s", change)
			}
		}
		for _, key := range keys {
			value := fields[key]
			delete(fields, key)
			reject("missing " + key)
			fields[key] = nil
			reject("null " + key)
			fields[key] = value
		}
		fields["extra"] = true
		reject("unknown key")
		delete(fields, "extra")
	}
}

func TestBackupFormatInvalid(t *testing.T) {
	const mac = "02:AB:CD:EF:12:34"
	for _, tc := range [][2]string{
		{`"capybara"`, `"other"`}, {`"version":1`, `"version":2`}, {`"version":1`, `"version":"1"`},
		{`"version":1`, `"version":1,"version":1`}, {`"hostname"`, `"Hostname"`},
		{`"maxSessions"`, `"maxSessions":64,"maxSessions"`},
		{`"maxSessions"`, `"port":0,"maxSessions"`}, {`"maxSessions"`, `"port":null,"maxSessions"`},
		{`"maxSessions"`, `"port":22,"maxSessions"`}, {`"maxSessions"`, `"port":65536,"maxSessions"`},
		{`"maxSessions"`, `"port":"9090","maxSessions"`}, {`"maxSessions"`, `"port":9090.5,"maxSessions"`},
		{`"maxSessions"`, `"port":9090,"port":9090,"maxSessions"`},
		{`"enabled"`, `"enabled":false,"\u0065nabled"`}, {`"name"`, `"name":"test","name"`},
		{`"mac"`, `"mac":"x","mac"`}, {`"enabled":false`, `"enabled":0`},
		{"Office-Router", "-test"}, {"Asia/Shanghai", "../etc/passwd"}, {"Asia/Shanghai", `Asia/\nShanghai`},
		{"Office.LAN.", "*.example"}, {"2001:0db8::1", "192.168.1.1/24"},
		{"259200", "259201"}, {`"maxSessions":64`, `"maxSessions":0`},
		{"04:00", "24:00"}, {"[1,7]", "[null,7]"}, {"[1,7]", "[7,7]"}, {"[1,7]", "[]"}, {"[1,7]", "[1,2,3,4,5,6,7,1]"},
		{mac, "00:00:00:00:00:00"}, {mac, "01:23:45:67:89:ab"}, {mac, "02-ab-cd-ef-12-34"},
		{`"mac":`, `"mac":"02:ab:cd:ef:12:34","note":"a"},{"mac":`},
		{` 客厅 \ud83d\ude42 `, "  "}, {"客厅", `客厅\t`}, {"客厅", "\xff"}, {"客厅", `\ud800`},
		{"客厅", strings.Repeat("猫", 64)},
	} {
		changed := strings.Replace(backupV1, tc[0], tc[1], 1)
		if changed == backupV1 {
			t.Fatalf("missing fixture token %q", tc[0])
		}
		if _, err := parseBackup([]byte(changed)); err == nil {
			t.Errorf("accepted %q -> %q", tc[0], tc[1])
		}
	}
	for _, data := range []string{"", "null", "[]", backupV1 + "{}", backupV1 + "x", backupV1[:len(backupV1)-1]} {
		if _, err := parseBackup([]byte(data)); err == nil {
			t.Errorf("accepted invalid JSON %q", data)
		}
	}
}

func TestBackupFormatSize(t *testing.T) {
	data := []byte(backupV1 + strings.Repeat(" ", maxBackupBytes-len(backupV1)))
	if _, err := parseBackup(data); err != nil {
		t.Fatal(err)
	}
	if _, err := parseBackup(append(data, ' ')); err == nil {
		t.Fatal("oversized backup accepted")
	}
}
