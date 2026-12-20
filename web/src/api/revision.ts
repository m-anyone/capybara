// 配置版本与对应的读取结果一起保留, 提交时由服务端在写锁内核对.
export function isRevision(value: unknown): value is string {
  return typeof value === "string" && /^[0-9a-f]{32}$/.test(value);
}
