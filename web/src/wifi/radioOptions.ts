import type { WiFiNetwork, WiFiRadio, WiFiRadioSettings } from "../api/wifi.ts";
import { isDualBandRadio } from "./bands.ts";

export type EditableRadio = WiFiRadio & { settings: WiFiRadioSettings };

export function canEditRadio(radio: WiFiRadio): radio is EditableRadio {
  const s = radio.settings;
  return !!s && isDualBandRadio(radio) && !!(s.channels.length || s.powers.length);
}

// 同一网卡可能承载双频 WiFi 的第二个接口, 以及由 OpenWrt 直接管理的热点.
export function affectedSSIDs(radio: EditableRadio, networks: WiFiNetwork[]) {
  const names = new Set(radio.settings.ssids);
  for (const network of networks) {
    if (network.radio === radio.id || network.secondary === radio.id) names.add(network.ssid);
  }
  return [...names];
}

const names = new Map([
  ["NOHT", "传统模式"], ["HT", "WiFi 4"], ["VHT", "WiFi 5"], ["HE", "WiFi 6"], ["EHT", "WiFi 7"],
]);

// OpenWrt 的 htmode 同时表示无线代际和宽度. 保留已有的特殊值, 只提供设备报告的可选组合.
export function splitMode(value: string) {
  const match = /^(HT|VHT|HE|EHT)(20|40|80|160|320)([+-]?)$/.exec(value);
  const mode = match?.[1] ?? value;
  const width = match ? Number(match[2]) : value === "NOHT" ? 20 : 0;
  const label = names.get(mode) ?? (value || "系统默认");
  const widthLabel = width ? width + " MHz" + (match?.[3] ?? "") : value ? "—" : "系统默认";
  return { mode, width, label, widthLabel };
}

export function radioOptions(settings: WiFiRadioSettings, htmode: string) {
  function choices(values: string[], current: string) {
    return [...new Set([...values, current])];
  }
  const channels = settings.channels.length ? ["auto", ...settings.channels.map(String)] : [];
  const powers = settings.powers.length ? ["", ...settings.powers.map(String)] : [];
  const available = choices(settings.htmodes, settings.htmode);
  const { mode, width } = splitMode(htmode);

  function widthsFor(key: string) {
    return available.filter(item => splitMode(item).mode === key)
      .sort((a, b) => splitMode(a).width - splitMode(b).width);
  }

  return {
    channels: choices(channels, settings.channel),
    powers: choices(powers, settings.txpower),
    modes: [...new Set(available.map(item => splitMode(item).mode))],
    widths: widthsFor(mode),
    // 切换无线代际时优先保留原宽度, 其次取设备支持的较小宽度.
    changeMode(key: string) {
      const options = widthsFor(key);
      return options.filter(item => splitMode(item).width <= width).at(-1) ?? options[0];
    },
  };
}

export function channelLabel(value: string) {
  return value === "auto" ? "自动" : value || "系统默认";
}

export function powerLabel(value: string) {
  return value ? value + " dBm" : "系统默认";
}
