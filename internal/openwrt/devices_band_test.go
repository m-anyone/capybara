package openwrt

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestStationBand(t *testing.T) {
	for _, tc := range []struct {
		mhz          int
		config, want string
	}{
		{2412, "5g", "2g"}, {2484, "", "2g"}, {5180, "", "5g"}, {5825, "", "5g"},
		{5935, "", "6g"}, {5955, "", "6g"}, {0, "5g", "5g"}, {0, "2g", "2g"},
		{0, "", ""}, {0, "auto", ""}, {3000, "", ""}, {5, "", ""},
	} {
		st := deviceStation{Frequency: tc.mhz, Band: tc.config}
		if got := st.band(); got != tc.want {
			t.Errorf("frequency=%d, band=%q: got %q, want %q", tc.mhz, tc.config, got, tc.want)
		}
	}
}

// 模拟同名 AP 的三种频率来源, 以及按 ifname 回退到 netifd 配置.
const fakeStationData = `
let ports = {}, lookups = 0;
let bus = { list: function() { return ["hostapd.ap0", "hostapd.ap1", "hostapd.ap2"]; } };
function call(obj, method, args) {
    if (obj == "network.wireless" && method == "status") {
        lookups++;
        return {radio0:{config:{band:"2g"}, interfaces:[{ifname:"ap3"}]}};
    }
    if (obj == "iwinfo") {
        if (method == "devices") return {devices:["ap0","ap3","ap4"]};
        if (method == "info") return {mode:"Master",ssid:"Test",frequency:args.device == "ap0" ? 5180 : 0};
        if (method == "assoclist" && (args.device == "ap3" || args.device == "ap4"))
            return {results:[{mac:"02:00:00:00:00:04"}]};
    }
    if (method == "get_clients") return {
        freq: obj == "hostapd.ap1" ? 2412 : 0,
        clients:{"02:00:00:00:00:01":{assoc:true},"02:00:00:00:00:02":{assoc:false}}
    };
    if (method == "get_status" && obj == "hostapd.ap2") return {freq:5955};
    return {};
}
`

const checkStationData = `
let actual = {};
for (let s in stations) actual[s.dev] = s.frequency || s.band;
if (lookups != 1 || length(stations) != 5 || actual.ap0 !== 5180 || actual.ap1 !== 2412 ||
    actual.ap2 !== 5955 || actual.ap3 !== "2g" || actual.ap4 !== "") {
    printf("unexpected bands: %J", actual);
    exit(1);
}
print("ok");
`

func TestDeviceStationsScript(t *testing.T) {
	bin, err := exec.LookPath("ucode")
	if err != nil {
		t.Skip("ucode unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-")
	cmd.Stdin = strings.NewReader(fakeStationData + deviceStationsCode + checkStationData)
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "ok" {
		t.Fatalf("station data: %v: %s", err, out)
	}
}
