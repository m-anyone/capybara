import { validPlan, type RebootPlan } from "./reboot.ts";
import { validPort } from "./settings.ts";
import { readJSON, request, responseError, SessionError, validHostname } from "./session.ts";

export interface ConfigPreview {
  port?: number;
  hostname: string;
  timezone: string;
  hosts: number;
  deviceNotes: number;
  sessionTTLSeconds: number;
  maxSessions: number;
  rebootPlan: RebootPlan;
}

export interface NativePreview {
  board: string;
  model: string;
  target: string;
  version: string;
  files: number;
}

const formats = {
  config: { path: "/api/session/config", mime: "application/json", maxBytes: 4 * 1024 * 1024 },
  openwrt: { path: "/api/session/openwrt-backup", mime: "application/gzip", maxBytes: 16 * 1024 * 1024 },
} as const;
type Format = keyof typeof formats;

function checkSize(format: Format, file: Blob, response?: Response) {
  if (file.size > formats[format].maxBytes) {
    throw response ? responseError(response, format, 413) : new SessionError(413, format);
  }
}

async function transfer(format: Format, method: "GET" | "POST" | "PUT", file?: Blob): Promise<Response | null> {
  const { path, mime } = formats[format];
  const headers = new Headers();
  if (file) {
    checkSize(format, file);
    headers.set("Content-Type", mime);
  }
  // OpenWrt 原生备份的下载也需要同源请求标记, 恢复时单独确认写入.
  if (format === "openwrt") {
    headers.set("X-Capybara-Request", "1");
    if (method === "PUT") headers.set("X-Capybara-Confirm", "restore-openwrt");
  }
  // 切换管理端口时给防火墙重载和失败恢复留出时间.
  const signal = format === "openwrt" ? AbortSignal.timeout(60_000)
    : method === "PUT" ? AbortSignal.timeout(120_000) : undefined;
  const response = await request(path, method, file, signal, headers);
  if (response.status === 401) return null;
  if (response.status !== (method === "PUT" ? 204 : 200)) {
    throw responseError(response, format === "config" && method === "PUT" ? "importConfig" : format);
  }
  return response;
}

async function download(format: Format): Promise<Blob | null> {
  const response = await transfer(format, "GET");
  if (!response) return null;
  // 校验返回的文件类型, 按原始字节保存 JSON 或 gzip 备份.
  const type = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
  if (type !== formats[format].mime) throw responseError(response, format, 0);
  const file = await response.blob();
  if (!file.size) throw responseError(response, format, 0);
  checkSize(format, file, response);
  return file;
}

export function exportConfig(): Promise<Blob | null> {
  return download("config");
}

export function exportOpenWrt(): Promise<Blob | null> {
  return download("openwrt");
}

function validPreview(data: ConfigPreview): boolean {
  return typeof data?.hostname === "string" && validHostname(data.hostname)
    && (data.port === undefined || validPort(data.port))
    && typeof data.timezone === "string" && data.timezone.length <= 128
    && /^[A-Za-z0-9_+-]+(?:[ /][A-Za-z0-9_+-]+)*$/.test(data.timezone)
    && Number.isSafeInteger(data.hosts) && data.hosts >= 0 && data.hosts <= 256
    && Number.isSafeInteger(data.deviceNotes) && data.deviceNotes >= 0
    && Number.isSafeInteger(data.sessionTTLSeconds) && data.sessionTTLSeconds >= 60 && data.sessionTTLSeconds <= 72 * 3600
    && Number.isSafeInteger(data.maxSessions) && data.maxSessions >= 1 && data.maxSessions <= 1024
    && validPlan(data.rebootPlan);
}

export async function previewConfig(file: Blob): Promise<ConfigPreview | null> {
  const response = await transfer("config", "POST", file);
  if (!response) return null;
  const data = await readJSON<ConfigPreview>(response, "config");
  if (!validPreview(data)) throw responseError(response, "config", 0);
  return data;
}

export async function previewOpenWrt(file: Blob): Promise<NativePreview | null> {
  const response = await transfer("openwrt", "POST", file);
  if (!response) return null;
  const data = await readJSON<NativePreview>(response, "openwrt");
  const validField = (value: string) => typeof value === "string" && value.trim() !== "" && !/\p{Cc}/u.test(value);
  if (!data || ![data.board, data.model, data.target, data.version].every(validField)
    || !Number.isSafeInteger(data.files) || data.files < 1) {
    throw responseError(response, "openwrt", 0);
  }
  return data;
}

export async function importConfig(file: Blob): Promise<true | number | null> {
  const response = await transfer("config", "PUT", file);
  if (!response) return null;
  // 预览仅展示备份内容, 实际切换以导入结果中的端口为准.
  const changed = response.headers.get("X-Capybara-Port");
  if (changed === null) return true;
  if (!/^\d{1,5}$/.test(changed) || !validPort(Number(changed))) throw responseError(response, "config", 0);
  return Number(changed);
}

export async function importOpenWrt(file: Blob): Promise<true | null> {
  // 恢复成功后由用户选择重启时机.
  return await transfer("openwrt", "PUT", file) ? true : null;
}
