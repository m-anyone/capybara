import { readJSON, request, responseError, SessionError, validHostname, type Session } from "./session.ts";

export interface HostnameSnapshot {
  hostname: string;
  configured: string;
}

export interface HostnameUpdate {
  hostname: string;
  expectedHostname: string;
  expectedConfigured: string;
}

const endpoint = "/api/session/hostname";

// 旧配置可能由其他工具写入, 原样保留以便核对. 新名称单独按设备名规则校验.
function validSnapshot(value: HostnameSnapshot) {
  const valid = (name: unknown, limit: number) => typeof name === "string" && !/[\p{Cc}\p{Cs}]/u.test(name)
    && new TextEncoder().encode(name).length <= limit;
  return valid(value?.hostname, 64) && value.hostname.length > 0 && valid(value.configured, 253);
}

export async function loadHostname(signal?: AbortSignal): Promise<HostnameSnapshot | null> {
  const response = await request(endpoint, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "hostname");
  const snapshot = await readJSON<HostnameSnapshot>(response, "hostname");
  if (!validSnapshot(snapshot)) throw responseError(response, "hostname", 0);
  return snapshot;
}

export async function setHostname(hostname: string, expected: HostnameSnapshot): Promise<Session | null> {
  if (!validHostname(hostname) || !validSnapshot(expected)) throw new SessionError(400, "saveHostname");
  const body = { hostname, expectedHostname: expected.hostname, expectedConfigured: expected.configured };
  let response: Response | undefined;
  try {
    response = await request(endpoint, "PUT", body, AbortSignal.timeout(35_000));
    if (response.status === 401) return null;
    if (!response.ok) throw responseError(response, "saveHostname");
    const session = await readJSON<Session>(response, "saveHostname");
    if (session?.user !== "root" || typeof session.system?.hostname !== "string" || !session.system.hostname) {
      throw responseError(response, "saveHostname", 0);
    }
    if (session.system.hostname !== hostname) throw responseError(response, "saveHostname", 412);
    return session;
  } catch (cause) {
    // 网络中断或成功响应损坏时, 由用户用原名称和同一份快照重试.
    if (cause instanceof SessionError && ![0, 408, 502, 504].includes(cause.status)) throw cause;
    throw response ? responseError(response, "saveHostname", 409) : new SessionError(409, "saveHostname");
  }
}
