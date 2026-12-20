import { strict as assert } from "node:assert";
import { test } from "node:test";
import { DeviceHostnameChanged, deviceHostnameError, loadDeviceHostname, saveDeviceHostname } from "../src/api/deviceHostname.ts";
import { SessionError } from "../src/api/session.ts";

const mac = "02:ab:cd:ef:00:01";
const revision = "a".repeat(32);
const endpoint = "/api/session/device-hostname";
const current = { mac, hostname: "Mac.lan", revision };

test("读取 DHCP 主机名时接受已有域名, 保存和清空均携带同一 MAC 的配置版本", async t => {
  const { signal } = new AbortController();
  const writes: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    if (init.method === "GET") {
      assert.equal(url, endpoint + "?mac=" + encodeURIComponent(mac));
      assert.equal(init.signal, signal);
      return Response.json({ ...current, mac: mac.toUpperCase() });
    }
    assert.equal(url, endpoint);
    assert.equal(init.method, "PUT");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    const body = JSON.parse(String(init.body));
    writes.push(body);
    return Response.json({ ...body, revision: "b".repeat(32) });
  });
  assert.deepEqual(await loadDeviceHostname(mac.toUpperCase(), signal), current);
  const names = ["jupiter-1", "A".repeat(63), ""];
  for (const hostname of names) {
    assert.deepEqual(await saveDeviceHostname({ mac: mac.toUpperCase(), hostname, revision }),
      { mac, hostname, revision: "b".repeat(32) });
  }
  assert.deepEqual(writes, names.map(hostname => ({ mac, hostname, revision })));
});

test("无效主机名, DHCP 控制指令和非法版本均在请求前拦截", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({}));
  for (const hostname of ["-pc", "pc-", "a".repeat(64), "电脑", "abc.lan", "a\n", " ", "12", "1h", "20W", "ignore", "INFINITE"]) {
    assert.ok(deviceHostnameError(hostname));
    await assert.rejects(saveDeviceHostname({ mac, hostname, revision }), SessionError);
  }
  await assert.rejects(loadDeviceHostname("ff:ff:ff:ff:ff:ff"), SessionError);
  await assert.rejects(saveDeviceHostname({ mac, hostname: "", revision: "" }), SessionError);
  assert.equal(api.mock.callCount(), 0);
});

test("主机名保存与冲突均校验目标设备, 仅接受与提交值一致的成功响应", async t => {
  const id = "0123456789abcdef";
  const conflict = { status: 412, headers: { "X-Request-ID": id } };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(current, conflict));
  const save = () => saveDeviceHostname({ mac, hostname: "jupiter", revision });
  await assert.rejects(save(), err => err instanceof DeviceHostnameChanged &&
    err.current.hostname === current.hostname && err.current.revision === revision && err.message.includes(id));
  for (const patch of [
    { mac: "02:00:00:00:00:02" }, { hostname: null }, { hostname: "a\nb" }, { hostname: "a".repeat(254) }, { revision: "bad" },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...current, ...patch }, conflict));
    await assert.rejects(save(), err => err instanceof SessionError && err.status === 0);
  }
  api.mock.mockImplementation(() => Response.json(current));
  await assert.rejects(save(), /响应异常/);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadDeviceHostname(mac), null);
  assert.equal(await save(), null);
  for (const [status, expected] of [[409, /已被占用/], [422, /静态租约/], [423, /待应用/], [424, /恢复/]] as const) {
    api.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(save(), expected);
  }
});
