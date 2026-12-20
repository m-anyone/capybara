import { strict as assert } from "node:assert";
import { test } from "node:test";
import { blockNoteError, DeviceBlockChanged, loadDeviceBlocks, toggleDeviceBlock } from "../src/api/deviceBlocks.ts";
import { SessionError } from "../src/api/session.ts";

const mac = "02:ab:cd:ef:00:01";
const device = { mac, note: "客厅电视" };
const other = { mac: "02:00:00:00:00:02", note: "" };

test("拉黑时去掉备注首尾空白, 取消时核对原备注, 返回名单保留离线设备", async t => {
  const writes: unknown[] = [];
  const { signal } = new AbortController();
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/device-blocks");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      return Response.json({ devices: [] });
    }
    assert.equal(init.method, "PUT");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    const body = JSON.parse(String(init.body));
    writes.push(body);
    const devices = [other];
    if (body.blocked) devices.push({ mac: mac.toUpperCase(), note: "  " + device.note + " " });
    return Response.json({ devices });
  });
  assert.deepEqual(await loadDeviceBlocks(signal), new Map());
  assert.deepEqual(await toggleDeviceBlock(mac.toUpperCase(), false, " " + device.note + " "), new Map([[other.mac, ""], [mac, device.note]]));
  assert.deepEqual(await toggleDeviceBlock(mac, true, device.note), new Map([[other.mac, ""]]));
  assert.deepEqual(writes, [
    { mac, blocked: true, expectedBlocked: false, note: device.note },
    { mac, blocked: false, expectedBlocked: true, expectedNote: device.note },
  ]);
});

test("拉黑备注支持留空, 去掉首尾空白后按 Unicode 码点计数", () => {
  const note = "灯💡".repeat(32);
  assert.equal(blockNoteError("　"), "");
  assert.equal(blockNoteError("  " + note + "　"), "");
  assert.match(blockNoteError(note + "a"), /64/);
});

test("拒绝非法设备标识, 重复名单, 非法备注和与目标不符的写入结果", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ devices: [other] }));
  await assert.rejects(toggleDeviceBlock("ff:ff:ff:ff:ff:ff", false, ""), SessionError);
  for (const invalid of ["🖥".repeat(65), "a\nb", "a\r", "\ta", "b\0", "设备\u0085", "\u007f", "\ud800"]) {
    assert.ok(blockNoteError(invalid));
    for (const blocked of [true, false]) await assert.rejects(toggleDeviceBlock(mac, blocked, invalid), SessionError);
  }
  assert.equal(api.mock.callCount(), 0);
  await assert.rejects(toggleDeviceBlock(mac, false, ""), /响应异常/);
  api.mock.mockImplementation(() => Response.json({ devices: [device] }));
  await assert.rejects(toggleDeviceBlock(mac, false, "其他备注"), /响应异常/);
  await assert.rejects(toggleDeviceBlock(mac, true, device.note), /响应异常/);
  for (const devices of [null, [null], [device, { ...device, mac: mac.toUpperCase() }],
    [{ ...device, note: "a\nb" }], [{ ...device, note: null }], [{ ...device, mac: "invalid" }]]) {
    api.mock.mockImplementation(() => Response.json({ devices }));
    await assert.rejects(loadDeviceBlocks(), /响应异常/);
    api.mock.mockImplementation(() => Response.json({ devices }, { status: 412 }));
    await assert.rejects(toggleDeviceBlock(mac, false, ""), /响应异常/);
  }
});

test("冲突时回读最新名单, 登录过期和无线配置冲突分别处理", async t => {
  const id = "0123456789abcdef";
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ devices: [device] },
    { status: 412, headers: { "X-Request-ID": id } }));
  await assert.rejects(toggleDeviceBlock(mac, false, ""), err => err instanceof DeviceBlockChanged &&
    err.current.get(mac) === device.note && err.message.includes(id));
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadDeviceBlocks(), null);
  assert.equal(await toggleDeviceBlock(mac, true, ""), null);
  for (const [status, expected] of [[409, /重新加载/], [422, /MAC 过滤/], [424, /等待恢复/], [500, /回滚/]] as const) {
    api.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(toggleDeviceBlock(mac, false, ""), expected);
  }
});
