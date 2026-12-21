import { routerClock } from "../api/time.ts";

const options = { dateStyle: "short", timeStyle: "medium", hourCycle: "h23" } as const;
const localTime = new Intl.DateTimeFormat("sv-SE", options);
let cachedZone: string | undefined;
let formatter: Intl.DateTimeFormat | undefined;

// 同一批设备共用格式化器, 由时区规则决定各条历史记录当时的夏令时偏移.
function zoneTime(zone: string) {
  if (zone !== cachedZone) {
    cachedZone = zone;
    try {
      formatter = new Intl.DateTimeFormat("sv-SE", { ...options, timeZone: zone });
    } catch {
      formatter = undefined;
    }
  }
  return formatter;
}

function elapsedText(seconds: number) {
  if (seconds < 0) return "等待校时";
  if (seconds < 60) return "刚刚";
  if (seconds < 3600) return Math.floor(seconds / 60) + " 分钟前";
  if (seconds < 86400) return Math.floor(seconds / 3600) + " 小时前";
  return Math.floor(seconds / 86400) + " 天前";
}

// 旧版本或浏览器缺少时区信息时, 先回退到路由器当前偏移, 再按浏览器时区展示.
export function lastOnline(lastSeen: number, routerTime?: string, timeZone?: string) {
  const epoch = lastSeen * 1000;
  const elapsed = (routerTime ? Date.parse(routerTime) : Date.now()) - epoch;
  const clock = timeZone ? zoneTime(timeZone) : undefined;
  const absolute = clock ? clock.format(epoch) : routerTime
    ? routerClock(routerTime, -elapsed).toISOString().slice(0, 19).replace("T", " ")
    : localTime.format(epoch);
  return { absolute, relative: elapsedText(elapsed / 1000), iso: new Date(epoch).toISOString() };
}
