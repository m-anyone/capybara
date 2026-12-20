import { strict as assert } from "node:assert";
import { test } from "node:test";
import { DeviceNoteChanged, loadDevices, noteError, saveDeviceNote, type Device } from "../src/api/devices.ts";
import { message, SessionError } from "../src/api/session.ts";
import { deviceBand } from "../src/devices/connection.ts";

const row: Device = {
  mac: "02:AB:CD:EF:00:01", hostname: "tablet", addresses: ["192.168.1.2", "fd00::2"],
  connection: "wifi", interface: "phy0-ap0", ssid: "Home", signal: -48, connectedSeconds: 0, note: "平板",
};
const mac = row.mac.toLowerCase();
const endpoint = "/api/session/devices";

test("同源读取支持取消, 返回小写 MAC 和缺少地址或信号的设备", async t => {
  const { signal } = new AbortController();
  const wired: Device = { ...row, mac: "00:00:00:00:00:01", connection: "wired", signal: null, ssid: "", fixedIp: "192.168.1.80" };
  const unknown: Device = {
    ...wired, mac: "fe:00:00:00:00:02", connection: "unknown", addresses: [], connectedSeconds: null,
    interface: "", hostname: "", note: "",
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

test("备注按 Unicode 码点计数, 保存和清空携带规范化的 MAC 和原值", async t => {
  const note = "灯💡".repeat(32);
  assert.equal(noteError("  " + note + "　"), "");
  assert.match(noteError(note + "a"), /64/);
  assert.equal(noteError("　"), "");
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.method, "PUT");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.ok(init.signal instanceof AbortSignal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.equal(headers.get("X-Capybara-Request"), "1");
    const body = JSON.parse(String(init.body));
    sent.push(body);
    return Response.json({ ...body, mac: row.mac });
  });
  assert.deepEqual(await saveDeviceNote(row.mac, " " + note + "　", ""), { mac, note });
  assert.deepEqual(await saveDeviceNote(mac, " 　 ", note), { mac, note: "" });
  assert.deepEqual(sent, [{ mac, note, expectedNote: "" }, { mac, note: "", expectedNote: note }]);
});

test("备注冲突只接受同一设备的最新值, 保留请求编号并等待用户确认", async t => {
  const id = "1234567890abcdef";
  const conflict = { status: 412, headers: { "X-Request-ID": id } };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ mac, note: "" }, conflict));
  await assert.rejects(saveDeviceNote(mac, "客厅", "平板"), err => err instanceof DeviceNoteChanged &&
    err.current === "" && err.message.includes(id) && /备注已变化/.test(message(err)));
  assert.equal(api.mock.callCount(), 1);
  for (const latest of [{ mac, note: null }, { mac, note: "a\nb" }, { mac: "02:00:00:00:00:02", note: "他人" }]) {
    api.mock.mockImplementation(() => Response.json(latest, conflict));
    await assert.rejects(saveDeviceNote(mac, "", "平板"), err => err instanceof SessionError && err.status === 502);
  }
});

test("校验原始控制字符, 非法 Unicode 和非单播 MAC, 避免发送无效写请求", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({}));
  for (const note of ["\n", "a\r", "\ta", "b\0", "设备\u0085", "\u007f", "\ud800", "🖥".repeat(65)]) {
    assert.ok(noteError(note));
    await assert.rejects(saveDeviceNote(mac, note, ""), SessionError);
    await assert.rejects(saveDeviceNote(mac, "", note), SessionError);
  }
  for (const invalid of [
    "", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:23:45:67:89:ab", "33:33:00:00:00:01",
    "02:00:00:00:00", "02:00:00:00:00:00:01", "0:00:00:00:00:01", "02-00-00-00-00-01", mac + " ", mac + "\n",
  ]) await assert.rejects(saveDeviceNote(invalid, "平板", ""), /MAC/);
  assert.equal(api.mock.callCount(), 0);
});

test("校验连接设备响应结构和备注保存结果中的设备标识", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({}));
  for (const patch of [
    { mac: null }, { note: "a\nb" }, { addresses: [1] }, { connection: "bad" }, { connectedSeconds: -1 },
    { signal: "none" }, { ssid: null }, { band: 5 }, { interface: [] }, { hostname: undefined }, { fixedIp: "fd00::1" },
  ]) {
    api.mock.mockImplementation(() => Response.json({ devices: [{ ...row, ...patch }] }));
    await assert.rejects(loadDevices(), SessionError);
  }
  api.mock.mockImplementation(() => Response.json({ devices: null }));
  await assert.rejects(loadDevices(), SessionError);
  api.mock.mockImplementation(() => Response.json({ mac: "02:00:00:00:00:02", note: "平板" }));
  await assert.rejects(saveDeviceNote(mac, "平板", ""), SessionError);
  api.mock.mockImplementation(() => Response.json({ mac, note: "旧值" }));
  await assert.rejects(saveDeviceNote(mac, "平板", ""), SessionError);
});

test("设备接口处理登录过期与读写错误, 使用本地文案", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadDevices(), null);
  assert.equal(await saveDeviceNote(mac, "平板", ""), null);
  api.mock.mockImplementation(() => new Response("internal detail", { status: 400 }));
  await assert.rejects(saveDeviceNote(mac, "", "平板"), /备注无效/);
  api.mock.mockImplementation(() => new Response("internal detail", { status: 503 }));
  await assert.rejects(loadDevices(), err => message(err) === "连接设备加载失败, 请稍后重试");
  await assert.rejects(saveDeviceNote(mac, "平板", ""), err => message(err) === "设备备注保存失败, 请稍后重试");
});
