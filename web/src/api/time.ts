const clock = /^(?:[01]\d|2[0-3]):[0-5]\d$/;
const timestamp = /^(\d{4}-\d\d-\d\d)T(\d\d:\d\d):[0-5]\d(?:\.\d+)?(?:Z|[+-](\d\d:\d\d))$/;

export function validClock(value: string): boolean {
  return typeof value === "string" && clock.test(value);
}

// 以路由器报告的当地日期和偏移为准, 同时排除 JS 会自动进位的非法日期.
export function validRouterTime(value: string): boolean {
  if (typeof value !== "string") return false;
  const parts = timestamp.exec(value);
  if (!parts || !Number.isFinite(Date.parse(value))) return false;
  const [, date, time, offset] = parts;
  return validClock(time) && (!offset || validClock(offset)) && new Date(date).toISOString().startsWith(date);
}

// 用 UTC 的日历运算处理设备上报的当地日期, 避免被浏览器所在时区二次换算.
export function routerClock(routerTime: string, elapsed: number) {
  return new Date(Date.parse(routerTime.slice(0, 19) + "Z") + elapsed);
}
