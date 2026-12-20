import type { DeviceTraffic } from "../api/traffic.ts";

export const periods = [
  { name: "当天", days: 1 },
  { name: "三天", days: 3 },
  { name: "七天", days: 7 },
  { name: "三十天", days: 30 },
  { name: "累计", days: 0 },
] as const;

export function trafficCaption({ start, resetAt }: Pick<DeviceTraffic, "start" | "resetAt">, index: number) {
  // nlbwmon 的每日周期固定为 24 小时, 各档统计都包含当天. 起算时间沿用路由器的时区.
  const { days } = periods[index];
  if (resetAt && (days === 0 || Date.parse(resetAt) >= Date.parse(start) - (days - 1) * 86_400_000)) {
    return resetAt.slice(0, 19).replace("T", " ") + " 起算";
  }
  return days === 0 ? "包含系统保留的全部记录" : "按路由器时间每天 " + start.slice(11, 16) + " 起算";
}
