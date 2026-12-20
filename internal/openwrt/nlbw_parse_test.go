package openwrt

import (
	"context"
	"maps"
	"os/exec"
	"strings"
	"testing"
)

func TestTrafficDevice(t *testing.T) {
	const body = `{
		"data":[
			[9007199254740993,"02:AB:CD:EF:12:34",123,7],
			[1,"00:00:00:00:00:00",123,2],
			[1,null,123,2],
			[1,"unknown",123,2],
			[0,"02:11:22:33:44:55",123,0],
			[2,"02:ab:cd:ef:12:\u00334",123,9]
		],
		"extra":{"nested":[1,2]},
		"columns":["tx_bytes","mac","conns","rx_bytes"]
	}`
	want := map[string]Traffic{
		"02:ab:cd:ef:12:34": {Upload: 9007199254740995, Download: 16},
		"02:11:22:33:44:55": {},
	}
	rows, err := parseNLBW([]byte(body))
	if err != nil || !maps.Equal(rows, want) {
		t.Fatalf("all = %v, %v", rows, err)
	}
	c := nlbwClient(t, body, nlbwPath, "-c", "json", "-g", "mac", "-o", "mac")
	for _, mac := range []string{"02:ab:cd:ef:12:34", "02:11:22:33:44:55", "02:aa:bb:cc:dd:ee"} {
		got, found, err := c.TrafficDevice(t.Context(), strings.ToUpper(mac))
		expected, present := want[mac]
		if err != nil || got != expected || found != present {
			t.Errorf("device %s = %v, %v, %v", mac, got, found, err)
		}
	}
}

func TestNLBWDeviceOverflow(t *testing.T) {
	// 所有设备合计可能超过 uint64. 仅单台设备溢出时报告错误.
	const body = `{"columns":["mac","tx_bytes","rx_bytes"],"data":[
		["02:00:00:00:00:01",1,2],
		["02:00:00:00:00:02",18446744073709551615,0],
		["02:00:00:00:00:03",1,0]
	]}`
	got, found, err := parseNLBWDevice([]byte(body), "02:00:00:00:00:01")
	if err != nil || !found || got != (Traffic{Upload: 1, Download: 2}) {
		t.Fatal(got, found, err)
	}
}

func TestNLBWRejectsPartialSamples(t *testing.T) {
	const header = `{"columns":["mac","rx_bytes","tx_bytes"],"data":[`
	const sample = header + `["02:11:22:33:44:55",1,2]`
	for _, raw := range []string{
		`{"data":[]}`, `{"data":null,"columns":["mac","rx_bytes","tx_bytes"]}`,
		sample, sample + `]`, sample + `]} {}`, sample + `],"data":[]}`,
		sample + `,null]}`, sample + `,[1,0,0]]}`, sample + `,["02:11:22:33:44:56",0]]}`,
		sample + `,["02:11:22:33:44:56","5",1]]}`, sample + `,["02:11:22:33:44:56",1,1.5]]}`,
		sample + `,["02:11:22:33:44:55",18446744073709551615,0]]}`,
		sample + `,["02:11:22:33:44:56",0,18446744073709551615],["02:11:22:33:44:56",0,1]]}`,
	} {
		if rows, err := parseNLBW([]byte(raw)); err != errResponse || rows != nil {
			t.Errorf("all = %v, %v for %s", rows, err, raw)
		}
		got, found, err := parseNLBWDevice([]byte(raw), "02:11:22:33:44:55")
		if err != errResponse || found || got != (Traffic{}) {
			t.Errorf("device = %v, %v, %v for %s", got, found, err, raw)
		}
	}
}

func TestTrafficDeviceErrors(t *testing.T) {
	const mac = "02:11:22:33:44:55"
	client := func(out string) *Client {
		return nlbwClient(t, out, nlbwPath, "-c", "json", "-g", "mac", "-o", "mac")
	}
	if _, _, err := new(Client).TrafficDevice(t.Context(), "bad"); err != errResponse {
		t.Fatal(err)
	}
	if _, _, err := client("broken").TrafficDevice(t.Context(), mac); err != ErrInvalidTrafficSample {
		t.Fatal(err)
	}
	if _, _, err := client(strings.Repeat("x", maxResponse+1)).TrafficDevice(t.Context(), mac); err != errResponse {
		t.Fatal(err)
	}
	c := &Client{run: func(*exec.Cmd) error { return context.DeadlineExceeded }}
	if _, _, err := c.TrafficDevice(t.Context(), mac); err != ErrNLBWStopped {
		t.Fatal(err)
	}
}
