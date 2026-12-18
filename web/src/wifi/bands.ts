import type { WiFiInput, WiFiRadio } from "../api/wifi";

type Bands = Pick<WiFiInput, "radio" | "secondary">;

export function bandIDs({ radio, secondary }: Bands) {
  return secondary ? [radio, secondary] : radio ? [radio] : [];
}

export function isDualBandRadio({ band }: WiFiRadio) {
  return band === "2g" || band === "5g";
}

// 优先选择已启用的设备, 同时存在 2.4 GHz 和 5 GHz 时默认双频合一.
export function initialInput(radios: WiFiRadio[]): WiFiInput {
  const available = [...radios].sort((a, b) => Number(a.disabled) - Number(b.disabled));
  const low = available.find(r => r.band === "2g");
  const high = available.find(r => r.band === "5g");
  const first = low && high ? low : available[0];
  return {
    radio: first?.id ?? "", secondary: low && high ? high.id : undefined,
    ssid: "", password: "", enabled: true, internet: true, lan: false, admin: false,
    encryption: first?.band === "6g" ? "sae" : "sae-mixed",
  };
}

export function toggleBand(radios: WiFiRadio[], selection: Bands, item: WiFiRadio): Bands {
  const current = bandIDs(selection);
  if (current.includes(item.id)) {
    return { radio: current.find(id => id !== item.id) ?? "", secondary: undefined };
  }
  // 同一频段选中另一块无线设备时替换旧设备, 保留另一频段.
  const peer = isDualBandRadio(item) && radios.find(r =>
    current.includes(r.id) && r.band !== item.band && isDualBandRadio(r));
  if (!peer) return { radio: item.id, secondary: undefined };
  return item.band === "2g" ? { radio: item.id, secondary: peer.id } : { radio: peer.id, secondary: item.id };
}
