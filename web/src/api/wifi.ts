import { readJSON, request, responseError, SessionError } from "./session.ts";
import { readRuntime, type WiFiBandRuntime } from "./wifiRuntime.ts";
import { readRadioSettings, wiFiRadioDfs, wiFiRadioError, type WiFiRadioInput, type WiFiRadioSettings } from "./radio.ts";
import {
  expectedAccess, passwordError, prepareWiFiUpdate, ssidError, validAccess,
  validGateway, validID, validRadios, validRef, wiFiError,
} from "./wifiValidation.ts";

export { canEditWiFiPassword, prepareWiFiUpdate, wiFiBandError, wiFiEditError, wiFiError } from "./wifiValidation.ts";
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

export type WiFiAccess = { internet: boolean; lan: boolean; admin: boolean };

export interface WiFiUpdate {
  newSSID?: string;
  password?: string;
  encryption?: WiFiInput["encryption"];
  enabled?: boolean;
  radios?: string[];
  access?: WiFiAccess;
}

const endpoint = "/api/session/wifi";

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
  if (wiFiError(input)) throw new SessionError(400, "wifi");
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

export async function deleteWiFi(network: WiFiRef & { secondary?: string }): Promise<WiFiConfig | null> {
  const ref = reference(network);
  // 删除范围以弹窗展示的原始网卡为准, 连接数和运行状态可随时变化.
  const expectedRadios = network.secondary === undefined ? [ref.radio] : [ref.radio, network.secondary];
  if (!validRadios(expectedRadios)) throw new SessionError(400, "wifi");
  const response = await request(endpoint, "DELETE", { ...ref, expectedRadios }, AbortSignal.timeout(60_000));
  if (response.status === 409) throw responseError(response, "wifiDelete");
  return readWiFi(response);
}

export async function editWiFi(ref: WiFiRef, newSSID: string, password = ""): Promise<WiFiConfig | null> {
  if (ssidError(newSSID) || (password !== "" && passwordError(password))) throw new SessionError(400, "wifi");
  // 原名称用于核对目标. 空密码省略字段, 由路由器保留现有凭据.
  const body = { ...reference(ref), newSSID, password: password || undefined };
  return readWiFi(await request(endpoint, "PATCH", body, AbortSignal.timeout(60_000)));
}

export async function updateWiFi(network: WiFiNetwork, update: WiFiUpdate): Promise<WiFiConfig | null> {
  const fields = prepareWiFiUpdate(network, update);
  if (typeof fields === "string" || !Object.keys(fields).length) throw new SessionError(400, "wifi");
  const access = fields.access && { ...fields.access, expectedAccess: expectedAccess(network) };
  const body = { ...reference(network), update: { ...fields, access } };
  return readWiFi(await request(endpoint, "PATCH", body, AbortSignal.timeout(90_000)));
}

export async function setWiFiAccess(
  network: WiFiNetwork, internet: boolean, lan: boolean, admin: boolean,
): Promise<WiFiConfig | null> {
  const ref = reference(network);
  // 弹窗确认时携带打开时的权限. 连接数和无线状态变化仍允许提交.
  const before = expectedAccess(network);
  if (!validAccess({ internet, lan, admin }) || !validAccess(before)
    || (before.gateway && !validGateway(before.gateway))) throw new SessionError(400, "wifi");
  const body = { ...ref, internet, lan, admin, expectedAccess: before };
  return readWiFi(await request(endpoint, "PUT", body, AbortSignal.timeout(90_000)));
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
  loadWiFi, addWiFi, editWiFi, updateWiFi, deleteWiFi, setWiFiAccess, setWiFiEnabled, setWiFiBands, setWiFiRadio,
};
export type WiFiAPI = typeof wifiAPI;
