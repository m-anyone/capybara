import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadDevices, validMAC, type Device } from "../src/api/devices.ts";
import { message, SessionError } from "../src/api/session.ts";
import { deviceBand } from "../src/devices/connection.ts";

const row: Device = {
  mac: "02:AB:CD:EF:00:01", hostname: "tablet", addresses: ["192.168.1.2", "fd00::2"],
  connection: "wifi", interface: "phy0-ap0", ssid: "Home", signal: -48, connectedSeconds: 0,
};
const mac = row.mac.toLowerCase();
const endpoint = "/api/session/devices";

test("同源读取支持取消, 返回小写 MAC 和缺少地址或信号的设备", async t => {
  const { signal } = new AbortController();
  const wired: Device = { ...row, mac: "00:00:00:00:00:01", connection: "wired", signal: null, ssid: "", fixedIp: "192.168.1.80" };
  const unknown: Device = {
    ...wired, mac: "fe:00:00:00:00:02", connection: "unknown", addresses: [], connectedSeconds: null,
    interface: "", hostname: "",
  };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json({ devices: [row, wired, unknown] });
  });
  assert.deepEqual(await loadDevices(signal), [{ ...row, mac }, wired, unknown]);
  api.mock.mockImplementation(() => Response.json({ devices: [] }));
  assert.deepEqual(await loadDevices(), []);
});

test("同名 WiFi 按设备显示连接频段, 兼容缺少频段的设备", async t => {
  const devices = ["2g", "5g", "6g", "unknown", undefined].map((band, i) =>
    ({ ...row, mac: "02:ab:cd:ef:00:0" + i, band }));
  t.mock.method(globalThis, "fetch", async () => Response.json({ devices }));
  assert.deepEqual((await loadDevices())?.map(deviceBand), ["2.4 GHz", "5 GHz", "6 GHz", "", ""]);
  assert.equal(deviceBand({ connection: "wired", band: "2g" }), "");
  assert.equal(deviceBand({ connection: "unknown", band: "5g" }), "");
});

test("读取旧版设备响应时只保留当前字段", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ devices: [{ ...row, note: "平板" }] }));
  assert.deepEqual(await loadDevices(), [{ ...row, mac }]);
  api.mock.mockImplementation(() => Response.json({ devices: [{ ...row, note: "a\nb" }] }));
  assert.deepEqual(await loadDevices(), [{ ...row, mac }]);
});

test("设备标识只接受格式完整的非零单播 MAC", () => {
  assert.ok(validMAC(row.mac));
  for (const invalid of [
    "", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:23:45:67:89:ab", "33:33:00:00:00:01",
    "02:00:00:00:00", "02:00:00:00:00:00:01", "0:00:00:00:00:01", "02-00-00-00-00-01", mac + " ", mac + "\n",
  ]) assert.equal(validMAC(invalid), false);
});

test("校验连接设备响应结构", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({}));
  for (const patch of [
    { mac: null }, { addresses: [1] }, { connection: "bad" }, { connectedSeconds: -1 },
    { signal: "none" }, { ssid: null }, { band: 5 }, { interface: [] }, { hostname: undefined }, { fixedIp: "fd00::1" },
  ]) {
    api.mock.mockImplementation(() => Response.json({ devices: [{ ...row, ...patch }] }));
    await assert.rejects(loadDevices(), SessionError);
  }
  api.mock.mockImplementation(() => Response.json({ devices: null }));
  await assert.rejects(loadDevices(), SessionError);
});

test("设备接口处理登录过期与读取错误, 使用本地文案", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadDevices(), null);
  api.mock.mockImplementation(() => new Response("internal detail", { status: 503 }));
  await assert.rejects(loadDevices(), err => message(err) === "连接设备加载失败, 请稍后重试");
});
