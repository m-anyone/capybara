import type { Device } from "../api/devices.ts";

export function deviceBand({ connection, band }: Pick<Device, "connection" | "band">): string {
  if (connection !== "wifi") return "";
  if (band === "2g") return "2.4 GHz";
  if (band === "5g") return "5 GHz";
  if (band === "6g") return "6 GHz";
  return "";
}
