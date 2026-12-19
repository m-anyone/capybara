import type { WiFiRadio } from "./wifi.ts";

export interface WiFiRadioInput {
  channel: string;
  htmode: string;
  txpower: string;
}

export interface WiFiRadioSettings extends WiFiRadioInput {
  revision: string;
  channels: number[];
  dfs: number[];
  htmodes: string[];
  powers: number[];
  ssids: string[];
  currentChannel?: number;
  currentWidth?: number;
  currentPower?: number;
}

function validRevision(value: string) {
  return typeof value === "string" && /^[0-9a-f]{32}$/.test(value);
}

function option(value: string) {
  return typeof value === "string" && /^[a-zA-Z0-9_.+-]{0,32}$/.test(value);
}

function channelNumber(value: number) {
  return Number.isSafeInteger(value) && value > 0 && value <= 196;
}

function power(value: number) {
  return Number.isSafeInteger(value) && value >= 0 && value <= 60;
}

function list<T>(values: T[], valid: (value: T) => boolean) {
  return Array.isArray(values) && values.every(valid) && new Set(values).size === values.length;
}

// 当前配置可能由 LuCI 写入, 保留原值. 可选值和实时数据各自校验, 仅提取公开字段.
export function readRadioSettings(data: WiFiRadioSettings): WiFiRadioSettings | undefined {
  if (!validRevision(data?.revision) || !option(data.channel) || !option(data.htmode) || !option(data.txpower)
    || !list(data.channels, channelNumber) || !list(data.dfs, ch => data.channels.includes(ch))
    || !list(data.htmodes, value => !!value && option(value)) || !list(data.powers, power)
    || !Array.isArray(data.ssids) || !data.ssids.every(name => typeof name === "string" && !/\p{Cc}/u.test(name))
    || (data.currentChannel !== undefined && !channelNumber(data.currentChannel))
    || (data.currentPower !== undefined && !power(data.currentPower))
    || (data.currentWidth !== undefined && ![5, 10, 20, 40, 80, 160, 320].includes(data.currentWidth))) {
    return;
  }
  const { revision, channel, htmode, txpower, channels, dfs, htmodes, powers, ssids } = data;
  const safe: WiFiRadioSettings = { revision, channel, htmode, txpower, channels, dfs, htmodes, powers, ssids };
  for (const key of ["currentChannel", "currentPower", "currentWidth"] as const) {
    if (data[key] !== undefined) safe[key] = data[key];
  }
  return safe;
}

// 5 GHz 扩展信道按区域起点对齐. 校验和 DFS 提醒都要覆盖主信道以外的 20 MHz 子信道.
function group(channel: number, width: number) {
  if (width === 20) return [channel];
  const base = channel >= 149 ? 149 : channel >= 100 ? 100 : 36;
  const first = base + Math.floor((channel - base) / (width / 5)) * (width / 5);
  return Array.from({ length: width / 20 }, (_, i) => first + 4 * i);
}

function widthOf(htmode: string) {
  return Number(htmode.match(/^(?:HT|VHT|HE|EHT)(20|40|80|160|320)[+-]?$/)?.[1] ?? 20);
}

export function wiFiRadioDfs(radio: WiFiRadio, { channel, htmode }: WiFiRadioInput): boolean {
  if (radio.band !== "5g" || !channel || channel === "auto" || !radio.settings) return false;
  const { dfs } = radio.settings;
  return group(Number(channel), widthOf(htmode)).some(ch => dfs.includes(ch));
}

function fitsWidth(band: string, channels: number[], ch: number, htmode: string): boolean {
  const width = widthOf(htmode);
  if (!channels.includes(ch)) return false;
  if (band === "2g" && ch === 14) return htmode === "NOHT";
  if (width === 20) return true;
  if (band === "2g") {
    return width === 40 && ch >= 1 && ch <= 13 && [ch - 4, ch + 4].some(n => n >= 1 && n <= 13 && channels.includes(n));
  }
  const required = group(ch, width);
  return required.includes(ch) && required.every(n => channels.includes(n));
}

export function wiFiRadioError(radio: WiFiRadio, input: WiFiRadioInput): string {
  const s = radio?.settings;
  if (!s || !validRevision(s.revision) || !["2g", "5g"].includes(radio.band)) return "请刷新无线网卡信息";
  if (!input || !option(input.channel) || !option(input.htmode) || !option(input.txpower)) return "请检查无线网卡设置";
  const { channel, htmode, txpower } = input;
  if (s.channel !== channel && (!s.channels.length || (channel !== "auto" && !s.channels.some(n => String(n) === channel)))) {
    return "请选择可用信道";
  }
  if (s.htmode !== htmode && (!s.htmodes.includes(htmode)
    || !/^(NOHT|HT(20|40)|(VHT|HE)(20|40|80|160))$/.test(htmode)
    || (radio.band === "2g" && (htmode.startsWith("VHT") || widthOf(htmode) > 40)))) {
    return "请选择支持的无线模式和信道宽度";
  }
  if (s.txpower !== txpower && (!s.powers.length || (txpower !== "" && !s.powers.some(n => String(n) === txpower)))) {
    return "请选择可用的最大发射功率";
  }
  if (s.channel !== channel || s.htmode !== htmode) {
    if (!s.channels.length) return "当前网卡没有可用信道, 请刷新后重试";
    // 自动选信道也要确保区域内至少存在一组可用信道.
    if (!channel || channel === "auto") {
      if (!s.channels.some(ch => fitsWidth(radio.band, s.channels, ch, htmode))) {
        return "当前网卡可用信道不足, 请减小信道宽度";
      }
    } else if (!fitsWidth(radio.band, s.channels, Number(channel), htmode)) {
      return "当前信道与宽度组合不可用, 请更换信道或减小宽度";
    }
  }
  return "";
}
