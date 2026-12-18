import { bandIDs } from "./bands.ts";
import type { WiFiNetwork, WiFiRadio } from "../api/wifi.ts";

export const modes = [
  { id: "psk2", name: "WPA2" },
  { id: "sae-mixed", name: "WPA2+3" },
  { id: "sae", name: "WPA3" },
] as const;

export function encryptionName(value: string) {
  if (value === "none") return "开放";
  return modes.find(mode => mode.id === value)?.name ?? value;
}

export function radioName({ band, id }: WiFiRadio, radios: WiFiRadio[]) {
  const label = band === "2g" ? "2.4 GHz" : band.replace(/^(\d+)g$/, "$1 GHz");
  if (!label) return id;
  return radios.some(r => r.id !== id && r.band === band) ? label + " · " + id : label;
}

export function bandName(network: WiFiNetwork, radios: WiFiRadio[]) {
  return bandIDs(network).map(id => {
    const item = radios.find(r => r.id === id);
    return item ? radioName(item, radios) : id;
  }).sort().join(" + ");
}
