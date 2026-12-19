import assert from "node:assert/strict";
import { test } from "node:test";
import type { WiFiNetwork } from "../src/api/wifi.ts";
import { connectionRisk } from "../src/wifi/actions.ts";

const network: WiFiNetwork = {
  id: "home", radio: "radio0", secondary: "radio1", ssid: "客厅", encryption: "psk2",
  disabled: false, internet: true, admin: true, canToggle: true, canChangeBands: true,
};

test("修改名称、密码或频段时提示重连, 连接数为零或未知时仍提醒", () => {
  for (const kind of ["edit", "bands"] as const) {
    assert.equal(connectionRisk({ kind, network }), "reconnect");
    assert.equal(connectionRisk({ kind, network: { ...network, connected: 0 } }), "reconnect");
    assert.equal(connectionRisk({ kind, network: { ...network, disabled: true } }), null);
  }
});

test("停用、删除、迁移或关闭管理权限时提示先切换管理入口", () => {
  for (const kind of ["delete", "isolate", "admin"] as const) {
    assert.equal(connectionRisk({ kind, network }), "switch");
  }
  assert.equal(connectionRisk({ kind: "power", network, enabled: false }), "switch");
});

test("新增、启用、开放管理页和调整转发权限保持普通确认", () => {
  assert.equal(connectionRisk({ kind: "add" }), null);
  assert.equal(connectionRisk({ kind: "power", network: { ...network, disabled: true }, enabled: true }), null);
  assert.equal(connectionRisk({ kind: "admin", network: { ...network, admin: false } }), null);
  assert.equal(connectionRisk({ kind: "lan", network }), null);
  assert.equal(connectionRisk({ kind: "internet", network }), null);
});
