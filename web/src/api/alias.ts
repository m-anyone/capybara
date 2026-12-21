// 在去掉首尾空白前拦截换行和控制字符, 与服务端一样按 Unicode 码点计数.
export function deviceAliasError(value: string): string {
  if (typeof value !== "string" || /[\p{Cc}\p{Cs}\u2028\u2029]/u.test(value)) return "请使用单行文本, 去掉控制字符";
  return [...value.trim()].length > 64 ? "设备别名最多 64 个字符" : "";
}

// 已保存的别名原样用于下一次提交的原值核对.
export function validDeviceAlias(value: string): boolean {
  return !deviceAliasError(value) && value === value.trim();
}
