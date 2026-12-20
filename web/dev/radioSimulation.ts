import { SessionError } from "../src/api/session.ts";
import {
  wiFiRadioError, type WiFiBandRuntime, type WiFiConfig, type WiFiRadio, type WiFiRadioInput, type WiFiRadioSettings,
} from "../src/api/wifi.ts";
import { bandIDs } from "../src/wifi/bands.ts";

export type FiveGHzState = Exclude<WiFiBandRuntime["state"], "disabled">;

function bandRuntime(radio: string, device: WiFiRadio | undefined, disabled: boolean, fiveGHz: FiveGHzState): WiFiBandRuntime {
  if (disabled || device?.disabled) return { radio, state: "disabled" };
  if (!device) return { radio, state: "unknown", reason: "unavailable" };
  const state = device.band === "5g" ? fiveGHz : "running";
  if (state === "failed") return { radio, state, reason: "setup_failed" };
  if (state === "unknown") return { radio, state, reason: "unavailable" };
  return { radio, state };
}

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
export function radioSnapshot(config: WiFiConfig, fiveGHz: FiveGHzState) {
  for (const radio of config.radios) {
    const s = radio.settings;
    if (!s) continue;
    const networks = config.networks.filter(n => bandIDs(n).includes(radio.id));
    const names = networks.map(n => n.ssid);
    if (names.length !== s.ssids.length || names.some((ssid, i) => ssid !== s.ssids[i])) {
      s.ssids = names;
      bump(s);
    }
    if (radio.disabled || !networks.some(n => !n.disabled) || (radio.band === "5g" && fiveGHz !== "running")) {
      delete s.currentWidth;
      delete s.currentChannel;
      delete s.currentPower;
      continue;
    }
    s.currentChannel = Number(s.channel) || (radio.band === "2g" ? 6 : 36);
    s.currentWidth = Number(s.htmode.match(/\d+$/)?.[0] ?? 20);
    s.currentPower = s.txpower === "" ? s.powers.at(-1) : Number(s.txpower);
  }
  // 运行状态只写入本次快照, 方便模拟故障恢复时重新显示原来的设备数.
  const snapshot = structuredClone(config);
  for (const network of snapshot.networks) {
    network.runtime = bandIDs(network).map(id =>
      bandRuntime(id, snapshot.radios.find(r => r.id === id), network.disabled, fiveGHz));
    if (network.runtime.every(band => band.state === "disabled")) network.connected = 0;
    else if (network.runtime.some(band => band.state !== "running")) network.connected = null;
  }
  return snapshot;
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
}
