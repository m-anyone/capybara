import { SessionError } from "../src/api/session.ts";
import {
  wiFiBandError, wiFiEditError, wiFiError, type WiFiAPI, type WiFiConfig, type WiFiRef,
} from "../src/api/wifi.ts";
import { bandIDs } from "../src/wifi/bands.ts";
import { editRadio, mt6000Radios, radioSnapshot, type FiveGHzState } from "./radioSimulation.ts";

// 每个逻辑 WiFi 独占一个 /24 网段, 同名双频共用网关. 删除后可重新分配空闲网段.
function nextGateway(config: WiFiConfig): string {
  for (let subnet = 240; subnet <= 254; subnet++) {
    const prefix = `192.168.${subnet}.`;
    if (!config.networks.some(row => row.gateway?.startsWith(prefix))) return prefix + "1";
  }
  throw new SessionError(409, "wifi");
}

const defaults = { disabled: false, canToggle: true, canChangeBands: true };

function mt6000(): WiFiConfig {
  return {
    radios: mt6000Radios(),
    networks: [
      {
        ...defaults, id: "home", ssid: "客厅", radio: "radio0", secondary: "radio1",
        encryption: "sae-mixed", internet: true, lan: true, admin: true, connected: 5, gateway: "192.168.240.1",
      },
      {
        ...defaults, id: "iot", ssid: "智能家居", radio: "radio0",
        encryption: "psk2", internet: false, lan: false, admin: false, connected: 2, gateway: "192.168.241.1",
      },
    ],
  };
}

// 每个页面独享模拟配置, 测试可传入旧版网络以验证迁移.
export function simulateWiFi(hardware: boolean | WiFiConfig = true): WiFiAPI & { set5GHzState(state: FiveGHzState): void } {
  const config: WiFiConfig = typeof hardware === "object" ? structuredClone(hardware)
    : hardware ? mt6000() : { radios: [], networks: [] };
  let fiveGHz: FiveGHzState = "running";
  const snapshot = () => radioSnapshot(config, fiveGHz);
  let counter = 0;
  function findNetwork(ref: WiFiRef) {
    const item = config.networks.find(n => n.id === ref.id && n.radio === ref.radio && n.ssid === ref.ssid);
    if (!item) throw new SessionError(409, "wifi");
    return item;
  }
  function findManaged(ref: WiFiRef) {
    const item = findNetwork(ref);
    if (!item.canToggle) throw new SessionError(409, "wifi");
    return item;
  }
  // 先校验所有目标频段, 再一次性启用无线设备, 保护同一设备上的其他热点.
  function enableRadios(ids: string[], currentID?: string) {
    const radios = ids.map(id => {
      const radio = config.radios.find(r => r.id === id);
      if (!radio) throw new SessionError(409, "wifi");
      if (radio.disabled && config.networks.some(n => n.id !== currentID && !n.disabled && bandIDs(n).includes(id))) {
        throw new SessionError(409, "wifi");
      }
      return radio;
    });
    for (const radio of radios) radio.disabled = false;
  }
  return {
    set5GHzState(state) { fiveGHz = state; },
    async loadWiFi() { return snapshot(); },
    async setWiFiRadio(ref, input) {
      editRadio(config, ref, input);
      return snapshot();
    },
    async addWiFi(input) {
      if (wiFiError(input, config)) throw new SessionError(400, "wifi");
      const { ssid, radio, secondary, encryption, enabled = true, internet, lan = false, admin = false } = input;
      const gateway = nextGateway(config);
      if (enabled) enableRadios(bandIDs(input));
      let id: string;
      do { id = "ap" + ++counter; } while (config.networks.some(row => row.id === id));
      config.networks.push({
        ...defaults, id, ssid, radio, secondary, encryption, disabled: !enabled,
        internet, lan, admin, connected: 0, gateway,
      });
      return snapshot();
    },
    async editWiFi(ref, newSSID, password = "") {
      const item = findNetwork(ref);
      if (wiFiEditError(item, newSSID, password, config)) throw new SessionError(400, "wifi");
      // 模拟终端重新关联, 仅保存名称和公开的加密方式.
      if (newSSID !== item.ssid || password) item.connected = 0;
      item.ssid = newSSID;
      if (password && item.encryption === "none") {
        const radio = config.radios.find(r => r.id === item.radio);
        item.encryption = radio?.band === "6g" ? "sae" : "psk2";
      }
      return snapshot();
    },
    async deleteWiFi(ref) {
      const item = findManaged(ref);
      config.networks = config.networks.filter(n => n !== item);
      return snapshot();
    },
    async setWiFiAccess(ref, internet, lan, admin) {
      const item = findManaged(ref);
      if ([internet, lan, admin].some(value => typeof value !== "boolean")) throw new SessionError(400, "wifi");
      if (ref.gateway !== item.gateway || ref.internet !== item.internet ||
        !!ref.lan !== !!item.lan || !!ref.admin !== !!item.admin) throw new SessionError(409, "wifi");
      // 旧共享网络首次保存权限时分配网关. 获取网关成功后一起更新三项权限.
      item.gateway ??= nextGateway(config);
      item.internet = internet;
      item.lan = lan;
      item.admin = admin;
      return snapshot();
    },
    async setWiFiEnabled(ref, enabled) {
      if (typeof enabled !== "boolean") throw new SessionError(400, "wifi");
      const item = findNetwork(ref);
      if (enabled) enableRadios(bandIDs(item), item.id);
      if (!enabled || item.disabled) item.connected = 0;
      item.disabled = !enabled;
      return snapshot();
    },
    async setWiFiBands(ref, radios) {
      const item = findManaged(ref);
      if (!item.canChangeBands) throw new SessionError(409, "wifi");
      if (wiFiBandError(radios, config, item.ssid, item.id)) throw new SessionError(400, "wifi");
      // 停用期间仅变更频段配置, 待下次开启 WiFi 时再启用无线设备.
      if (!item.disabled) enableRadios(radios, item.id);
      item.radio = radios[0];
      if (radios.length === 2) item.secondary = radios[1];
      else delete item.secondary;
      return snapshot();
    },
  };
}
