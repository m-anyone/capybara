// 仅接受四段十进制地址, 与 OpenWrt 侧 net/netip 的 IPv4 解析一致.
export function validIPv4(value: string): boolean {
  if (typeof value !== "string") return false;
  const parts = value.split(".");
  return parts.length === 4 && parts.every(part => /^(?:0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255);
}

// 与 OpenWrt 的 ValidDeviceIP 保持一致, 即使网段很大也排除环回, 链路本地等特殊地址.
export function validUnicastIPv4(value: string): boolean {
  if (!validIPv4(value)) return false;
  const [first, second] = value.split(".").map(Number);
  return first > 0 && first < 224 && first !== 127 && !(first === 169 && second === 254);
}
