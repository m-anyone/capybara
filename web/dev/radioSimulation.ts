import { SessionError } from "../src/api/session.ts";
import {
  wiFiRadioError, type WiFiConfig, type WiFiRadio, type WiFiRadioInput, type WiFiRadioSettings,
} from "../src/api/wifi.ts";
import { bandIDs } from "../src/wifi/bands.ts";

// 模拟一组地区可用信道和功率上限, 正式页面从路由器获取选项.
export function mt6000Radios(): WiFiRadio[] {
  return ["2g", "5g"].map((band, index) => {
    const low = band === "2g";
    return {
      id: "radio" + index, band, disabled: false,
      settings: {
        revision: String(index + 1).padStart(32, "0"), ssids: [],
        channel: "auto", htmode: low ? "HE20" : "HE80", txpower: "",
        channels: low ? Array.from({ length: 13 }, (_, i) => i + 1)
          : [36, 40, 44, 48, 52, 56, 60, 64, 149, 153, 157, 161, 165],
        dfs: low ? [] : [52, 56, 60, 64],
        htmodes: low ? ["NOHT", "HT20", "HT40", "HE20", "HE40"]
          : ["NOHT", "HT20", "HT40", "VHT20", "VHT40", "VHT80", "VHT160", "HE20", "HE40", "HE80", "HE160"],
        powers: Array.from({ length: low ? 21 : 24 }, (_, i) => i),
      },
    };
  });
}

function bump(settings: WiFiRadioSettings) {
  settings.revision = (BigInt("0x" + settings.revision) + 1n).toString(16).slice(-32).padStart(32, "0");
}

// 每次模拟变更后同时更新主频段和第二频段的影响列表. 关闭中的热点仍保留关联关系.
export function radioSnapshot(config: WiFiConfig) {
  for (const radio of config.radios) {
    const s = radio.settings;
    if (!s) continue;
    const networks = config.networks.filter(n => bandIDs(n).includes(radio.id));
    const names = networks.map(n => n.ssid);
    if (names.length !== s.ssids.length || names.some((ssid, i) => ssid !== s.ssids[i])) {
      s.ssids = names;
      bump(s);
    }
    if (radio.disabled || !networks.some(n => !n.disabled)) {
      delete s.currentWidth;
      delete s.currentChannel;
      delete s.currentPower;
      continue;
    }
    s.currentChannel = Number(s.channel) || (radio.band === "2g" ? 6 : 36);
    s.currentWidth = Number(s.htmode.match(/\d+$/)?.[0] ?? 20);
    s.currentPower = s.txpower === "" ? s.powers.at(-1) : Number(s.txpower);
  }
  return structuredClone(config);
}

export function editRadio(config: WiFiConfig, ref: WiFiRadio, input: WiFiRadioInput) {
  const radio = config.radios.find(row => row.id === ref.id);
  const s = radio?.settings;
  if (!radio || !s || s.revision !== ref.settings?.revision) throw new SessionError(409, "wifiRadio");
  if (wiFiRadioError(radio, input)) throw new SessionError(400, "wifiRadio");
  const { channel, htmode, txpower } = input;
  if (channel !== s.channel || htmode !== s.htmode || txpower !== s.txpower) {
    Object.assign(s, { channel, htmode, txpower });
    bump(s);
  }
  return radioSnapshot(config);
}
