import { isRevision } from "./revision.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";

const endpoint = "/api/session/recovery";
const ids = ["import", "wifi", "timezone", "limits", "reboot", "archive", "update"] as const;
const steps = ["hosts", "hostname", "timezone", "reboot"] as const;

export interface RecoveryTask {
  id: typeof ids[number];
  state: "waiting" | "running" | "blocked";
  steps?: (typeof steps[number])[];
}

export type RecoveryStatus = { revision: string; tasks: RecoveryTask[] };
export type RecoveryCommand = { id: RecoveryTask["id"]; expected: string };

// 只有完整的任务列表可以解除导入保护. 拒绝重复任务和来源不明的配置项.
function validTask(task: RecoveryTask) {
  if (!ids.includes(task?.id) || !["waiting", "running", "blocked"].includes(task.state)) return false;
  return task.steps === undefined || (task.id === "import" && Array.isArray(task.steps)
    && task.steps.length <= steps.length && task.steps.every(step => steps.includes(step))
    && new Set(task.steps).size === task.steps.length);
}

async function readStatus(response: Response, expected: number) {
  if (response.status === 401) return null;
  if (response.status !== expected) throw responseError(response, "recovery");
  const data = await readJSON<RecoveryStatus>(response, "recovery");
  if (!isRevision(data?.revision) || !Array.isArray(data.tasks) || data.tasks.length > ids.length
    || !data.tasks.every(validTask) || new Set(data.tasks.map(task => task.id)).size !== data.tasks.length) {
    throw responseError(response, "recovery", 0);
  }
  return data;
}

export async function loadRecovery(signal: AbortSignal) {
  return readStatus(await request(endpoint, "GET", undefined, signal), 200);
}

export async function retryRecovery(id: RecoveryTask["id"], expected: string, signal: AbortSignal) {
  if (!ids.includes(id) || !isRevision(expected)) throw new SessionError(400, "recovery");
  return readStatus(await request(endpoint, "POST", { id, expected }, signal), 202);
}
