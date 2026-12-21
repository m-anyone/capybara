import { deviceAliasError, validDeviceAlias } from "./alias.ts";
import { validMAC } from "./devices.ts";
import { logRequestId, readJSON, request, responseError, SessionError } from "./session.ts";

type DeviceAlias = { mac: string; alias: string };
export type DeviceAliasUpdate = DeviceAlias & { expectedAlias: string };

export class DeviceAliasChanged extends SessionError {
  readonly current: DeviceAlias;

  constructor(response: Response, current: DeviceAlias) {
    super(412, "deviceAlias", logRequestId(response));
    this.current = current;
  }
}

export async function saveDeviceAlias({ mac, alias, expectedAlias }: DeviceAliasUpdate) {
  if (!validMAC(mac) || deviceAliasError(alias) || !validDeviceAlias(expectedAlias)) {
    throw new SessionError(400, "deviceAlias");
  }
  mac = mac.toLowerCase();
  alias = alias.trim();
  const response = await request("/api/session/device-alias", "PUT", { mac, alias, expectedAlias });
  if (response.status === 401) return null;
  if (response.status !== 200 && response.status !== 412) throw responseError(response, "deviceAlias");
  // 只有同一台设备的最新别名才可用于冲突后的再次确认.
  const data = await readJSON<DeviceAlias>(response, "deviceAlias");
  if (!validMAC(data?.mac) || data.mac.toLowerCase() !== mac || !validDeviceAlias(data.alias)) {
    throw responseError(response, "deviceAlias", 0);
  }
  if (response.status === 412) throw new DeviceAliasChanged(response, { mac, alias: data.alias });
  if (data.alias !== alias) throw responseError(response, "deviceAlias", 0);
  return { mac, alias };
}
