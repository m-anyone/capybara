import { validPlan, type RebootPlan } from "./reboot.ts";
import { isRevision } from "./revision.ts";
import { validPort } from "./settings.ts";
import { readJSON, request, responseError, SessionError, validHostname } from "./session.ts";

export interface ConfigPreview {
  revision: string;
  port?: number;
  hostname: string;
  timezone: string;
  hosts: number;
  deviceNotes: number;
  sessionTTLSeconds: number;
  maxSessions: number;
  rebootPlan: RebootPlan;
}

const maxBytes = 4 * 1024 * 1024;

async function transfer(method: "GET" | "POST" | "PUT", file?: Blob, revision?: string): Promise<Response | null> {
  if (file && file.size > maxBytes) throw new SessionError(413, "config");
  // 切换管理端口时给防火墙重载和失败恢复留出时间.
  const signal = method === "PUT" ? AbortSignal.timeout(120_000) : undefined;
  const response = await request("/api/session/config", method, file, signal, revision);
  if (response.status === 401) return null;
  if (response.status !== (method === "PUT" ? 204 : 200)) {
    throw responseError(response, method === "PUT" ? "importConfig" : "config");
  }
  return response;
}

export async function exportConfig(): Promise<Blob | null> {
  const response = await transfer("GET");
  if (!response) return null;
  // 校验响应类型和大小, 按原始字节保存 JSON 配置.
  const type = response.headers.get("Content-Type")?.split(";")[0].trim().toLowerCase();
  if (type !== "application/json") throw responseError(response, "config", 0);
  const file = await response.blob();
  if (!file.size) throw responseError(response, "config", 0);
  if (file.size > maxBytes) throw responseError(response, "config", 413);
  return file;
}

function validPreview(data: ConfigPreview): boolean {
  return isRevision(data?.revision) && typeof data.hostname === "string" && validHostname(data.hostname)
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
  const response = await transfer("POST", file);
  if (!response) return null;
  const data = await readJSON<ConfigPreview>(response, "config");
  if (!validPreview(data)) throw responseError(response, "config", 0);
  return data;
}

export async function importConfig(file: Blob, revision: string): Promise<true | number | null> {
  if (!isRevision(revision)) throw new SessionError(400, "importConfig");
  const response = await transfer("PUT", file, revision);
  if (!response) return null;
  // 预览仅展示备份内容, 实际切换以导入结果中的端口为准.
  const changed = response.headers.get("X-Capybara-Port");
  if (changed === null) return true;
  if (!/^\d{1,5}$/.test(changed) || !validPort(Number(changed))) throw responseError(response, "config", 0);
  return Number(changed);
}
