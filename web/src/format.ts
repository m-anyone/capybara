export function duration(seconds: number) {
  const minutes = Math.floor(seconds / 60);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);
  if (seconds < 60) return `${seconds} 秒`;
  return [days && `${days} 天`, hours && `${hours % 24} 小时`, `${minutes % 60} 分钟`]
    .filter(Boolean).join(" ");
}

export function clockDuration(seconds: number): string {
  // 以 24 小时为一天, 单独显示完整天数和剩余时分秒.
  const days = Math.floor(seconds / 86400);
  const clock = [Math.floor(seconds / 3600) % 24, Math.floor(seconds / 60) % 60, Math.floor(seconds) % 60]
    .map(value => String(value).padStart(2, "0")).join(":");
  return days ? `${days} 天 ${clock}` : clock;
}

export function memory(bytes: number) {
  return `${Math.round(bytes / 1024 / 1024)} MiB`;
}
