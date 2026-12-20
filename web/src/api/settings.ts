import { readJSON, request, responseError, SessionError } from "./session.ts";

const endpoint = "/api/session/settings";
export interface Settings {
  port: number;
  fixed: boolean;
}

export function validPort(port: number) {
  return Number.isInteger(port) && port >= 1 && port <= 65535;
}

async function readSettings(response: Response, expected?: number): Promise<Settings | null> {
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "settings");
  const data = await readJSON<Settings>(response, "settings");
  if (!validPort(data?.port) || typeof data.fixed !== "boolean" || (expected !== undefined && data.port !== expected)) {
    throw responseError(response, "settings", 0);
  }
  return { port: data.port, fixed: data.fixed };
}

export async function loadSettings(signal?: AbortSignal) {
  return readSettings(await request(endpoint, "GET", undefined, signal));
}

export async function savePort(port: number, expectedPort: number) {
  if (!validPort(port) || !validPort(expectedPort)) throw new SessionError(400, "settings");
  return readSettings(await request(endpoint, "PUT", { port, expectedPort }, AbortSignal.timeout(120_000)), port);
}
