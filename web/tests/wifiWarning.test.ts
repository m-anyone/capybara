import assert from "node:assert/strict";
import { test } from "node:test";
import type { WiFiNetwork } from "../src/api/wifi.ts";
import { connectionRisk } from "../src/wifi/actions.ts";

const network: WiFiNetwork = {
  revision: "a".repeat(32),
  id: "home", radio: "radio0", secondary: "radio1", ssid: "客厅", encryption: "psk2",
  disabled: false, gateway: "192.168.240.1", internet: true, admin: true, canToggle: true, canChangeBands: true,
};

const access = { internet: true, lan: false, admin: false };

test("修改名称, 密码, 加密方式或频段时提示重连, 连接数为零或未知时仍提醒", () => {
  for (const update of [{ newSSID: "hello" }, { password: "password" }, { encryption: "sae" as const }, { radios: ["radio1"] }]) {
    assert.equal(connectionRisk(network, update), "reconnect");
    assert.equal(connectionRisk({ ...network, connected: 0 }, update), "reconnect");
    assert.equal(connectionRisk({ ...network, disabled: true }, update), null);
  }
});

test("停用, 删除, 迁移或关闭管理权限时优先提示切换管理入口", () => {
  assert.equal(connectionRisk(network, "delete"), "switch");
  assert.equal(connectionRisk({ ...network, gateway: undefined }, { access: { ...access, admin: true } }), "switch");
  assert.equal(connectionRisk(network, { access, newSSID: "Guest" }), "switch");
  assert.equal(connectionRisk(network, { enabled: false, password: "password" }), "switch");
});

test("启用, 开放管理页和调整转发权限保持普通确认", () => {
  assert.equal(connectionRisk({ ...network, disabled: true }, { enabled: true }), null);
  assert.equal(connectionRisk({ ...network, admin: false }, { access: { ...access, admin: true } }), null);
  assert.equal(connectionRisk(network, { access: { internet: false, lan: true, admin: true } }), null);
  assert.equal(connectionRisk(network, {}), null);
});
