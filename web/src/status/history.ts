import type { Session } from "../api/session.ts";

export const windowMs = 60_000;

export interface Point {
  time: number;
  uptime: number;
  wanDevice: string;
  wanUptime: number;
  cpu?: number;
  memory?: number;
  download?: number;
  upload?: number;
}

// 各曲线独立保留有效零值, 缺失或异常读数在对应位置留空.
function reading(value?: number, max = Infinity) {
  return value !== undefined && Number.isFinite(value) && value >= 0 && value <= max ? value : undefined;
}

export function append(history: Point[], system: Session["system"], time: number): Point[] {
  const { uptime, memoryTotal, memoryAvailable, wan } = system;
  const rate = wan.up ? wan.rate : undefined;
  const point: Point = {
    time, uptime, wanDevice: wan.device, wanUptime: wan.uptime,
    cpu: reading(system.cpuUsage, 100),
    memory: Number.isFinite(memoryTotal) && memoryTotal > 0 && reading(memoryAvailable, memoryTotal) !== undefined
      ? (memoryTotal - memoryAvailable) / memoryTotal * 100 : undefined,
    download: reading(rate?.download),
    upload: reading(rate?.upload),
  };

  // 与路由器的 15 秒采样有效期一致. 浏览器时钟回退或路由器重启时重新开始.
  const last = history.at(-1);
  if (!last || time < last.time || time - last.time > 15_000 || uptime < last.uptime) return [point];

  let recent = history.filter(item => item.time >= time - windowMs && item.time < time);
  // WAN 断开或重连只重置网速, 保留同一时间段的 CPU 和内存趋势.
  if (!wan.up || wan.device !== last.wanDevice || wan.uptime < last.wanUptime) {
    recent = recent.map(item => ({ ...item, download: undefined, upload: undefined }));
  }
  return [...recent, point];
}
