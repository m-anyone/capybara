import { readJSON, request, responseError, SessionError } from "./session.ts";
import { readRuntime, type WiFiBandRuntime } from "./wifiRuntime.ts";
import { readRadioSettings, wiFiRadioDfs, wiFiRadioError, type WiFiRadioInput, type WiFiRadioSettings } from "./radio.ts";

export { wiFiRadioDfs, wiFiRadioError, type WiFiRadioInput, type WiFiRadioSettings, type WiFiBandRuntime };

export interface WiFiConfig {
  radios: WiFiRadio[];
  networks: WiFiNetwork[];
}

export interface WiFiRadio {
  id: string;
  band: string;
  disabled: boolean;
  settings?: WiFiRadioSettings;
}

export interface WiFiRef {
  id: string;
  radio: string;
  ssid: string;
}

export interface WiFiNetwork extends WiFiRef {
  secondary?: string;
  encryption: string;
  disabled: boolean;
  internet: boolean;
  lan?: boolean;
  admin?: boolean;
  gateway?: string;
  canToggle: boolean;
  canChangeBands: boolean;
  connected?: number | null;
  runtime?: WiFiBandRuntime[];
}

export interface WiFiInput {
  radio: string;
  secondary?: string;
  ssid: string;
  encryption: "psk2" | "sae-mixed" | "sae";
  password: string;
  enabled?: boolean;
  internet: boolean;
  lan?: boolean;
  admin?: boolean;
}

const endpoint = "/api/session/wifi";
const encoder = new TextEncoder();

function validID(id: string): boolean {
  return typeof id === "string" && /^[A-Za-z0-9_]+$/.test(id);
}

function validGateway(value: string): boolean {
  if (typeof value !== "string") return false;
  const parts = value.split(".");
  return parts.length === 4 && parts.every(part => /^(?:0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255);
}

function ssidError(ssid: string): string {
  // 按 UTF-8 字节数限制 SSID, 保留名称前后的空格. 编码前先检查孤立代理项.
  if (typeof ssid !== "string" || !/\P{White_Space}/u.test(ssid)) return "请输入 WiFi 名称";
  if (/[\p{Cc}\p{Cs}]/u.test(ssid)) return "请去掉 WiFi 名称中的控制字符或无效字符";
  return encoder.encode(ssid).length > 32 ? "WiFi 名称最多 32 个 UTF-8 字节" : "";
}

function passwordError(password: string): string {
  return typeof password === "string" && /^[\x20-\x7e]{8,63}$/.test(password)
    ? "" : "WiFi 密码需为 8 到 63 个可打印的 ASCII 字符";
}

function validRef(ref: WiFiRef): boolean {
  return validID(ref?.id) && validID(ref.radio) && !ssidError(ref.ssid);
}

function validRadios(radios: string[]): boolean {
  return Array.isArray(radios) && validID(radios[0]) && (radios.length === 1 ||
    (radios.length === 2 && validID(radios[1]) && radios[0] !== radios[1]));
}

export function wiFiBandError(radios: string[], config: WiFiConfig, ssid: string, excludeID?: string): string {
  if (!validRadios(radios)) return "请选择一到两个不同的无线设备";
  const bands = radios.map(id => config.radios.find(row => row.id === id)?.band);
  if (bands.includes(undefined)) return "请选择当前路由器的无线设备";
  if (bands.length === 2 && !(bands.includes("2g") && bands.includes("5g"))) {
    return "双频 WiFi 需要同时选择 2.4 GHz 和 5 GHz";
  }
  if (excludeID !== undefined && bands[0] !== "2g" && bands[0] !== "5g") {
    return "切换频段时请选择 2.4 GHz 或 5 GHz";
  }
  return duplicateError(radios, config, ssid, excludeID);
}

// 双频网络在两个无线设备上都占用此名称. 编辑时只排除当前网络自身.
function duplicateError(radios: string[], config: WiFiConfig, ssid: string, excludeID?: string): string {
  const duplicate = config.networks.some(row => row.id !== excludeID && row.ssid === ssid
    && radios.some(id => id === row.radio || id === row.secondary));
  return duplicate ? "所选无线设备已有同名 WiFi" : "";
}

export function canEditWiFiPassword(encryption: string): boolean {
  // OpenWrt 的个人认证模式可附带 +ccmp 等加密套件.
  const mode = encryption.split("+", 1)[0];
  return encryption === "none" || ["psk", "psk2", "psk-mixed", "sae", "sae-mixed"].includes(mode);
}

export function wiFiEditError(network: WiFiNetwork, newSSID: string, password: string, config: WiFiConfig): string {
  if (newSSID !== network.ssid) {
    const radios = network.secondary ? [network.radio, network.secondary] : [network.radio];
    const error = ssidError(newSSID) || duplicateError(radios, config, newSSID, network.id);
    if (error) return error;
  }
  if (password === "") return "";
  return canEditWiFiPassword(network.encryption) ? passwordError(password) : "当前认证方式仅支持修改 WiFi 名称";
}

function inputError(input: WiFiInput, config?: WiFiConfig): string {
  if (!validID(input?.radio)) return "请选择无线设备";
  const radios = input.secondary === undefined ? [input.radio] : [input.radio, input.secondary];
  if (!validRadios(radios)) return "请选择不同的无线设备";
  const error = ssidError(input.ssid) || (config && wiFiBandError(radios, config, input.ssid));
  if (error) return error;
  const radio = config?.radios.find(row => row.id === input.radio);
  if (!["psk2", "sae-mixed", "sae"].includes(input.encryption)) return "请选择加密方式";
  if (radio?.band === "6g" && input.encryption !== "sae") return "6 GHz 频段仅支持 WPA3";
  const passwordIssue = passwordError(input.password);
  if (passwordIssue) return passwordIssue;
  if (input.enabled !== undefined && typeof input.enabled !== "boolean") return "请选择是否启用 WiFi";
  if (typeof input.internet !== "boolean") return "请选择是否允许访问公网";
  if (input.lan !== undefined && typeof input.lan !== "boolean") return "请选择是否允许与有线 LAN 互访";
  if (input.admin !== undefined && typeof input.admin !== "boolean") return "请选择是否允许访问管理页";
  return "";
}

export function wiFiError(input: WiFiInput, config: WiFiConfig): string {
  return inputError(input, config);
}

async function readWiFi(response: Response, action: "wifi" | "wifiRadio" = "wifi"): Promise<WiFiConfig | null> {
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, action);
  const data = await readJSON<WiFiConfig>(response, action);
  if (!Array.isArray(data?.radios) || !Array.isArray(data.networks)) throw responseError(response, action, 0);
  // 只保留列表展示所需的公开字段, 密码仅用于新增和编辑请求.
  const radios = data.radios.map(row => {
    if (!validID(row?.id) || typeof row.band !== "string" || typeof row.disabled !== "boolean") {
      throw responseError(response, action, 0);
    }
    const radio: WiFiRadio = { id: row.id, band: row.band, disabled: row.disabled };
    if (row.settings !== undefined) {
      radio.settings = readRadioSettings(row.settings);
      if (!radio.settings) throw responseError(response, action, 0);
    }
    return radio;
  });
  const networks = data.networks.map(row => {
    if (!validRef(row) || typeof row.encryption !== "string" || typeof row.disabled !== "boolean"
      || (row.secondary !== undefined && !validRadios([row.radio, row.secondary]))
      || (row.canChangeBands !== undefined && typeof row.canChangeBands !== "boolean")
      || (row.connected != null && (!Number.isSafeInteger(row.connected) || row.connected < 0))
      || (row.lan !== undefined && typeof row.lan !== "boolean")
      || (row.admin !== undefined && typeof row.admin !== "boolean")
      || (row.gateway !== undefined && !validGateway(row.gateway))
      || typeof row.internet !== "boolean" || typeof row.canToggle !== "boolean") {
      throw responseError(response, action, 0);
    }
    // 旧版接口缺省频段编辑能力. 连接数未知时保留空值, 与零台设备分开显示.
    const { id, radio, ssid, encryption, disabled, internet, canToggle, canChangeBands = false } = row;
    const network: WiFiNetwork = { id, radio, ssid, encryption, disabled, internet, canToggle, canChangeBands };
    if (row.secondary !== undefined) network.secondary = row.secondary;
    if (row.connected !== undefined) network.connected = row.connected;
    if (row.runtime !== undefined) network.runtime = readRuntime(row.runtime, radio, row.secondary);
    if (row.lan !== undefined) network.lan = row.lan;
    if (row.admin !== undefined) network.admin = row.admin;
    if (row.gateway !== undefined) network.gateway = row.gateway;
    return network;
  });
  return { radios, networks };
}

export async function loadWiFi(signal?: AbortSignal): Promise<WiFiConfig | null> {
  return readWiFi(await request(endpoint, "GET", undefined, signal));
}

export async function addWiFi(input: WiFiInput): Promise<WiFiConfig | null> {
  if (inputError(input)) throw new SessionError(400, "wifi");
  const { radio, secondary, ssid, encryption, password, enabled, internet, lan = false, admin = false } = input;
  // 单频沿用字符串字段, 双频按选择顺序发送两个无线设备 ID.
  const body = {
    radio: secondary === undefined ? radio : [radio, secondary], ssid, encryption, password, enabled, internet, lan, admin,
  };
  return readWiFi(await request(endpoint, "POST", body, AbortSignal.timeout(60_000)));
}

// 联合发送接口标识, 无线设备和名称, 供服务端识别已过期的页面数据.
function reference(ref: WiFiRef): WiFiRef {
  if (!validRef(ref)) throw new SessionError(400, "wifi");
  return { id: ref.id, radio: ref.radio, ssid: ref.ssid };
}

export async function deleteWiFi(ref: WiFiRef): Promise<WiFiConfig | null> {
  return readWiFi(await request(endpoint, "DELETE", reference(ref), AbortSignal.timeout(60_000)));
}

export async function editWiFi(ref: WiFiRef, newSSID: string, password = ""): Promise<WiFiConfig | null> {
  if (ssidError(newSSID) || (password !== "" && passwordError(password))) throw new SessionError(400, "wifi");
  // 原名称用于核对目标. 空密码省略字段, 由路由器保留现有凭据.
  const body = { ...reference(ref), newSSID, password: password || undefined };
  return readWiFi(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function setWiFiAccess(
  network: WiFiNetwork, internet: boolean, lan: boolean, admin: boolean,
): Promise<WiFiConfig | null> {
  const ref = reference(network);
  // 弹窗确认时携带打开时的权限. 连接数和无线状态变化仍允许提交.
  const expectedAccess = {
    gateway: network.gateway ?? "", internet: network.internet, lan: network.lan ?? false, admin: network.admin ?? false,
  };
  if ([internet, lan, admin, expectedAccess.internet, expectedAccess.lan, expectedAccess.admin].some(v => typeof v !== "boolean")
    || (expectedAccess.gateway && !validGateway(expectedAccess.gateway))) throw new SessionError(400, "wifi");
  const body = { ...ref, internet, lan, admin, expectedAccess };
  return readWiFi(await request(endpoint, "PUT", body, AbortSignal.timeout(60_000)));
}

// 单独提交目标启用状态, 保留路由器上的频段和访问权限.
export async function setWiFiEnabled(ref: WiFiRef, enabled: boolean): Promise<WiFiConfig | null> {
  if (typeof enabled !== "boolean") throw new SessionError(400, "wifi");
  const body = { ...reference(ref), enabled };
  return readWiFi(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function setWiFiBands(ref: WiFiRef, radios: string[]): Promise<WiFiConfig | null> {
  if (!validRadios(radios)) throw new SessionError(400, "wifi");
  const body = { ...reference(ref), radios: [...radios] };
  return readWiFi(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function setWiFiRadio(radio: WiFiRadio, input: WiFiRadioInput): Promise<WiFiConfig | null> {
  if (!validID(radio?.id) || radio.id.length > 64 || !radio.settings
    || !readRadioSettings(radio.settings) || wiFiRadioError(radio, input)) throw new SessionError(400, "wifiRadio");
  // 版本号对应用户确认的配置和影响范围. 只提交网卡标识及可编辑字段.
  const { channel, htmode, txpower } = input;
  const body = { id: radio.id, revision: radio.settings.revision, channel, htmode, txpower };
  return readWiFi(await request("/api/session/wifi-radio", "PUT", body, AbortSignal.timeout(60_000)), "wifiRadio");
}

export const wifiAPI = {
  loadWiFi, addWiFi, editWiFi, deleteWiFi, setWiFiAccess, setWiFiEnabled, setWiFiBands, setWiFiRadio,
};
export type WiFiAPI = typeof wifiAPI;
