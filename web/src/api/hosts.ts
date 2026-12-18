import { request, SessionError, validHostname } from "./session.ts";

export interface Host {
  name: string;
  ip: string;
}

const endpoint = "/api/session/hosts";
const limit = 256;

function canonicalName(input: string): string {
  if (typeof input !== "string") return "";
  const name = input.replace(/\.$/, "");
  if (!name || name.length > 253 || /(?:^|\.)\d+$/.test(name)) return "";
  // 先校验 ASCII 再转小写, 避免 Unicode 字符转换成合法标签.
  return name.split(".").every(validHostname) ? name.toLowerCase() : "";
}

function canonicalIP(ip: string): string {
  if (typeof ip !== "string" || ip.length > 45 || /[^0-9a-fA-F:.]/.test(ip)) return "";
  if (!ip.includes(":")) {
    // IPv4 仅接受四段严格十进制, 保持与 net/netip 一致.
    const parts = ip.split(".");
    return parts.length === 4 && parts.every(p => /^(?:0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255) ? ip : "";
  }
  try {
    // URL 解析器将 IPv6 压缩为标准十六进制, 再排除 IPv4 映射地址 ::ffff:0:0/96.
    const value = new URL("http://[" + ip + "]/").hostname.slice(1, -1);
    return /^::ffff:[a-f0-9]+:[a-f0-9]+$/.test(value) ? "" : value;
  } catch {
    return "";
  }
}

export function normalizeHost(host: Host): Host {
  return { name: canonicalName(host?.name), ip: canonicalIP(host?.ip) };
}

export function hostError(host: Host, others: Host[]): string {
  const { name, ip } = normalizeHost(host);
  if (!name) return "请输入有效的主机名或域名";
  if (!ip) return "请输入有效的 IPv4 或 IPv6 地址";
  if (others.length >= limit) return "最多添加 256 条主机记录";
  const v6 = ip.includes(":");
  if (others.some(other => canonicalName(other.name) === name && other.ip.includes(":") === v6)) {
    return v6 ? "该域名已有 IPv6 记录" : "该域名已有 IPv4 记录";
  }
  return "";
}

// 整表读写均校验同名同地址族的唯一性, 每个域名允许一条 A 和一条 AAAA.
function checkedHosts(hosts: Host[], status: number): Host[] {
  if (!Array.isArray(hosts) || hosts.length > limit) throw new SessionError(status, "hosts");
  const keys = new Set<string>();
  const rows: Host[] = [];
  for (const host of hosts) {
    const row = normalizeHost(host);
    const key = row.name + (row.ip.includes(":") ? ":6" : ":4");
    if (!row.name || !row.ip || keys.has(key)) throw new SessionError(status, "hosts");
    keys.add(key);
    rows.push(row);
  }
  return rows;
}

async function readHosts(response: Response, action: "hosts" | "saveHosts"): Promise<Host[] | null> {
  if (response.status === 401) return null;
  if (!response.ok) throw new SessionError(response.status, action);
  return checkedHosts((await response.json())?.hosts, 502);
}

export async function loadHosts(signal?: AbortSignal): Promise<Host[] | null> {
  return readHosts(await request(endpoint, "GET", undefined, signal), "hosts");
}

export async function saveHosts(hosts: Host[]): Promise<Host[] | null> {
  const body = { hosts: checkedHosts(hosts, 400) };
  return readHosts(await request(endpoint, "PUT", body), "saveHosts");
}
