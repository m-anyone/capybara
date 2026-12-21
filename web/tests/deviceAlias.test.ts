import { strict as assert } from "node:assert";
import { test } from "node:test";
import { deviceAliasError } from "../src/api/alias.ts";
import { DeviceAliasChanged, saveDeviceAlias } from "../src/api/deviceAlias.ts";
import { SessionError } from "../src/api/session.ts";

const mac = "02:ab:cd:ef:00:01";
const update = { mac, alias: "客厅电视", expectedAlias: "" };

test("保存和清空别名均携带同一 MAC 的原值, 首尾空白去除后按 Unicode 码点计数", async t => {
  const writes: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/device-alias");
    assert.equal(init.method, "PUT");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    const body = JSON.parse(String(init.body));
    writes.push(body);
    return Response.json({ mac: mac.toUpperCase(), alias: body.alias });
  });
  const alias = "灯💡".repeat(32);
  assert.deepEqual(await saveDeviceAlias({ ...update, mac: mac.toUpperCase(), alias: " " + alias + "　" }), { mac, alias });
  assert.deepEqual(await saveDeviceAlias({ mac, alias: "　", expectedAlias: alias }), { mac, alias: "" });
  assert.deepEqual(writes, [{ mac, alias, expectedAlias: "" }, { mac, alias: "", expectedAlias: alias }]);
});

test("请求前校验设备标识, 别名和原值", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(update));
  await assert.rejects(saveDeviceAlias({ ...update, mac: "ff:ff:ff:ff:ff:ff" }), SessionError);
  await assert.rejects(saveDeviceAlias({ ...update, expectedAlias: " x " }), SessionError);
  for (const alias of ["💡".repeat(65), "\n客厅", "a\tb", "b\0", "\u0085", "\ud800", "a\u2028b", "\u2029"]) {
    assert.ok(deviceAliasError(alias));
    await assert.rejects(saveDeviceAlias({ ...update, alias }), SessionError);
    await assert.rejects(saveDeviceAlias({ ...update, expectedAlias: alias }), SessionError);
  }
  assert.equal(api.mock.callCount(), 0);
});

test("保存冲突返回同一设备的最新别名, 重新确认时校验最新原值", async t => {
  const id = "0123456789abcdef";
  const current = { mac, alias: "卧室电视" };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(current,
    { status: 412, headers: { "X-Request-ID": id } }));
  await assert.rejects(saveDeviceAlias(update), err => err instanceof DeviceAliasChanged &&
    err.current.mac === mac && err.current.alias === current.alias && err.message.includes(id));
  api.mock.mockImplementation(async (_url: string, init: RequestInit) => {
    assert.deepEqual(JSON.parse(String(init.body)), { ...update, expectedAlias: current.alias });
    return Response.json({ mac, alias: update.alias });
  });
  assert.deepEqual(await saveDeviceAlias({ ...update, expectedAlias: current.alias }), { mac, alias: update.alias });
});

test("核对保存结果, 冲突响应, 登录状态和待清理设备", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ mac, alias: "其他" }));
  await assert.rejects(saveDeviceAlias(update), /响应异常/);
  for (const status of [200, 412]) {
    for (const row of [null, { mac }, { mac, alias: null }, { mac, alias: "a\nb" }, { mac, alias: " 旧 " },
      { mac: "02:00:00:00:00:02", alias: update.alias }]) {
      api.mock.mockImplementation(() => Response.json(row, { status }));
      await assert.rejects(saveDeviceAlias(update), err => err instanceof SessionError && err.status === 0);
    }
  }
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await saveDeviceAlias(update), null);
  for (const [status, expected] of [[404, /设备已移除/], [424, /清理/], [503, /保存失败/]] as const) {
    api.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(saveDeviceAlias(update), expected);
  }
});
