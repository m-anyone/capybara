import { isRevision } from "./revision.ts";
import { readJSON, request, responseError, saveSystemSetting, SessionError } from "./session.ts";
import { validRouterTime } from "./time.ts";

export interface Timezones {
  current: string;
  revision: string;
  zones: string[];
  routerTime: string;
}

const endpoint = "/api/session/timezone";

// 支持的时区由路由器提供, 名称中可包含空格.
function validZone(zone: string): boolean {
  return typeof zone === "string" && zone.length > 0 && zone.trim() === zone && !/[\x00-\x1f\x7f]/.test(zone);
}

async function readTimezones(response: Response, action: "timezone" | "saveTimezone"): Promise<Timezones | null> {
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, action);
  const data = await readJSON<Timezones>(response, action);
  if (!validZone(data?.current) || !isRevision(data.revision) || !Array.isArray(data.zones) || !data.zones.length
    || !data.zones.every(validZone) || !validRouterTime(data.routerTime)) {
    // 保存接口的 HTTP 502 表示 cron 重启失败且已回滚, 成功响应格式异常单独处理.
    throw responseError(response, action, action === "saveTimezone" ? 0 : 502);
  }
  return data;
}

export async function loadTimezones(signal?: AbortSignal): Promise<Timezones | null> {
  return readTimezones(await request(endpoint, "GET", undefined, signal), "timezone");
}

export async function setTimezone(zone: string, revision: string): Promise<Timezones | null> {
  if (!validZone(zone) || !isRevision(revision)) throw new SessionError(400, "saveTimezone");
  return readTimezones(await saveSystemSetting(endpoint, { zone, revision }), "saveTimezone");
}
