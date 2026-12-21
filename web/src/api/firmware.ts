import { isRevision } from "./revision.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";

const endpoint = "/api/session/firmware";
const actions = ["check", "setup", "download", "install"] as const;
const states = ["idle", "checking", "current", "available", "installingTool", "downloading", "ready", "installing", "failed", "unsupported"] as const;

export interface FirmwareStatus {
  current: string;
  latest?: string;
  revision: string;
  needsSetup: boolean;
  state: typeof states[number];
  size?: number;
  rootBytes?: number;
  queueAhead?: number;
  reason?: string;
}

export type FirmwareCommand = { action: typeof actions[number]; expected: string };

function validStatus(data: FirmwareStatus) {
  if (!states.includes(data?.state) || typeof data.current !== "string" || !isRevision(data.revision)
    || typeof data.needsSetup !== "boolean") return false;
  if (data.latest !== undefined && (typeof data.latest !== "string" || !/^\d+\.\d+\.\d+$/.test(data.latest))) return false;
  if (["available", "installingTool", "downloading", "ready", "installing"].includes(data.state)
    && (!data.current || !data.latest || data.current === data.latest)) return false;
  if (data.size !== undefined && (!Number.isSafeInteger(data.size) || data.size < 0)) return false;
  if (data.rootBytes !== undefined && (!Number.isSafeInteger(data.rootBytes) || data.rootBytes <= 0)) return false;
  if (data.queueAhead !== undefined && (data.state !== "downloading"
    || !Number.isSafeInteger(data.queueAhead) || data.queueAhead < 0)) return false;
  return data.reason === undefined || typeof data.reason === "string";
}

// 固件来源, 软件包及命令参数由路由器管理. 每次写入都绑定用户看到的状态版本.
export async function firmwareStatus(command?: FirmwareCommand, signal?: AbortSignal): Promise<FirmwareStatus | null> {
  if (command && (!actions.includes(command.action) || !isRevision(command.expected))) throw new SessionError(400, "firmware");
  const body = command && { action: command.action, expected: command.expected };
  const response = await request(endpoint, command ? "POST" : "GET", body, signal);
  if (response.status === 401) return null;
  if (response.status === 423) {
    const pending = response.headers.get("X-Capybara-Firmware-Pending");
    if (pending === "recovery") throw responseError(response, "firmwareRecovery");
    if (pending === "update") throw responseError(response, "firmwareUpdate");
  }
  if (response.status !== (command ? 202 : 200)) throw responseError(response, "firmware");
  const data = await readJSON<FirmwareStatus>(response, "firmware");
  if (!validStatus(data)) throw responseError(response, "firmware", 0);
  return data;
}
