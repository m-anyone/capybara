import type { WiFiBandRuntime, WiFiNetwork, WiFiRadio } from "../api/wifi.ts";
import { bandIDs } from "./bands.ts";
import { radioName } from "./labels.ts";

export const runtimeLabels = {
  running: "正常", starting: "启动中", dfs: "DFS 雷达检测", failed: "启动失败", disabled: "已停用", unknown: "状态未知",
} satisfies Record<WiFiBandRuntime["state"], string>;

const reasons = {
  setup_failed: "网卡启动重试次数已用尽",
  radio_down: "无线网卡未运行",
  ap_missing: "热点接口未创建",
  ap_disabled: "热点服务已停用",
  config_changed: "热点运行配置与当前设置不一致",
  unavailable: "暂时无法读取热点状态",
} satisfies Record<NonNullable<WiFiBandRuntime["reason"]>, string>;

// 频段顺序独立于 UCI 中的主次顺序, 状态始终与所属网卡配对.
export function networkRuntime(network: WiFiNetwork, radios: WiFiRadio[]) {
  const bands = bandIDs(network).map(id => {
    const radio = radios.find(r => r.id === id);
    const name = radio ? radioName(radio, radios) : id;
    const sample = network.runtime?.find(item => item.radio === id);
    const state = network.disabled || radio?.disabled ? "disabled" : sample?.state ?? "unknown";
    const detail = state === "failed" || state === "unknown" ? sample?.reason : undefined;
    const reason = detail ? reasons[detail] : state === "unknown" ? reasons.unavailable : "";
    return { id, name, state, reason };
  }).sort((a, b) => a.name.localeCompare(b.name));
  const partial = bands.some(band => band.state === "running") && bands.some(band => band.state === "failed");
  const details = bands.filter(band => band.reason).map(band => band.name + " " + band.reason);
  return { bands, partial, details };
}
