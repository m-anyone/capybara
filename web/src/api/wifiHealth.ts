import { readJSON, request, responseError, SessionError } from "./session.ts";
import type { WiFiRef } from "./wifi.ts";
import { expectedRadios, validRef } from "./wifiValidation.ts";

const services = ["bridge", "dhcp", "dns", "firewall", "internet"] as const;
const statuses = ["pass", "fail", "unknown", "skip"] as const;

export type WiFiCheck = (
  | { key: "radio"; radio: string }
  | { key: typeof services[number]; radio?: never }
) & { status: typeof statuses[number]; detail: string };

export async function checkWiFiHealth(ref: WiFiRef, signal?: AbortSignal): Promise<WiFiCheck[] | null> {
  if (!validRef(ref) || ref.id.length > 128) throw new SessionError(400, "wifiHealth");
  const { id, revision } = ref;
  const response = await request("/api/session/wifi-health", "POST", { id, revision }, signal);
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "wifiHealth");
  const data = await readJSON<{ checks: WiFiCheck[] }>(response, "wifiHealth");
  const invalid = () => responseError(response, "wifiHealth", 0);
  // 按原热点的网卡逐项匹配, 保证完整报告才可显示为通过.
  const expected = [
    ...expectedRadios(ref).map(radio => ({ key: "radio" as const, radio })),
    ...services.map(key => ({ key, radio: undefined })),
  ];
  if (!Array.isArray(data?.checks) || data.checks.length !== expected.length) throw invalid();
  return expected.map(target => {
    const check = data.checks.find(row => row?.key === target.key && row.radio === target.radio);
    if (!check || !statuses.includes(check.status) || typeof check.detail !== "string" ||
      !check.detail.trim() || check.detail.length > 512 || /\p{Cc}/u.test(check.detail)) throw invalid();
    const { status, detail } = check;
    return target.key === "radio" ? { ...target, status, detail } : { key: target.key, status, detail };
  });
}
