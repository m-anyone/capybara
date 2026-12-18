package openwrt

import "context"

type wifiEdit struct {
	WiFiRef
	NewSSID  string `json:"newSSID"`
	Password string `json:"password,omitempty"`
}

// 空密码表示沿用路由器上的密钥. 新密码与新增 WiFi 使用相同的校验规则.
func ValidWiFiEdit(newSSID, password string) bool {
	return validSSID(newSSID) && (password == "" || validWiFiPassword(password))
}

func (c *Client) EditWiFi(ctx context.Context, ref WiFiRef, newSSID, password string) error {
	if !ValidWiFiRef(ref) || !ValidWiFiEdit(newSSID, password) {
		return ErrInvalidWiFi
	}
	return c.changeWiFi(ctx, wifiChange{Edit: &wifiEdit{WiFiRef: ref, NewSSID: newSSID, Password: password}})
}

// 先核对所有频段, 再将修改合并到同一次无线配置提交中. 密钥只通过标准输入传递.
const wifiEditCode = `
    let rename = item.newSSID !== ap.ssid, changeKey = item.password != null;
    if (!rename && !changeKey) done("same");
    let separate = false;
    for (let s in group) {
        let mode = split(s.encryption || "none", "+")[0];
        if (changeKey && s.encryption && s.encryption !== "none" &&
            index(["psk","psk2","psk-mixed","sae","sae-mixed"], mode) < 0) done("invalid");
        for (let other in interfaces) {
            if (other.mode !== "ap" || other.ssid !== item.newSSID) continue;
            if (rename && other.device === s.device) done("conflict");
            // 保持原本独立的单频热点分开, 即使改完后两个频段名称和密钥都相同.
            if (length(group) === 1 && !s.capybara_group && !other.capybara_group && dual(s.device, other.device))
                separate = true;
        }
    }
    if (separate) set(item.id, "capybara_group", newGroupID());
    for (let s in group) {
        let id = s[".name"];
        if (rename) set(id, "ssid", item.newSSID);
        if (!changeKey) continue;
        if (!s.encryption || s.encryption === "none") {
            let six = devices[s.device].band === "6g";
            set(id, "encryption", six ? "sae" : "psk2");
            if (six) set(id, "ieee80211w", "2");
        }
        set(id, "key", item.password);
    }
`
