const states = ["running", "starting", "dfs", "failed", "disabled", "unknown"] as const;
const reasons = ["setup_failed", "radio_down", "ap_missing", "ap_disabled", "unavailable", "config_changed"] as const;

export interface WiFiBandRuntime {
  radio: string;
  state: typeof states[number];
  reason?: typeof reasons[number];
}

// 按配置中的网卡 ID 匹配, 一侧缺失、重复或状态异常时仍保留另一侧的读数.
export function readRuntime(value: unknown, primary: string, secondary?: string): WiFiBandRuntime[] {
  const rows = Array.isArray(value) ? value : [];
  return (secondary ? [primary, secondary] : [primary]).map(radio => {
    const matches = rows.filter(item => item?.radio === radio);
    const item = matches[0];
    if (matches.length !== 1 || !states.includes(item.state)) {
      return { radio, state: "unknown", reason: "unavailable" };
    }
    const result: WiFiBandRuntime = { radio, state: item.state };
    if (reasons.includes(item.reason)) result.reason = item.reason;
    return result;
  });
}
