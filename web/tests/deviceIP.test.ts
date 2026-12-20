import { strict as assert } from "node:assert";
import { test } from "node:test";
import { DeviceIPChanged, deviceIPError, loadDeviceIP, saveDeviceIP } from "../src/api/deviceIP.ts";
import { SessionError } from "../src/api/session.ts";

const endpoint = "/api/session/device-ip";
const mac = "02:ab:cd:ef:00:01";
const revision = "a".repeat(32);
const subnets = [
  { cidr: "192.168.240.0/23", gateway: "192.168.240.1" },
  { cidr: "10.0.0.128/30", gateway: "10.0.0.130" },
];
const current = { mac, revision, subnets, ip: "192.168.241.8" };

test("按子网掩码校验固定 IP, 保留跨八位组网段内合法的 .0 和 .255 地址", async t => {
  for (const ip of ["", "192.168.240.255", "192.168.241.0", "192.168.241.254", "10.0.0.129"]) {
    assert.equal(deviceIPError(ip, subnets), "");
  }
  assert.equal(deviceIPError("1.2.3.4", [{ cidr: "0.0.0.0/1", gateway: "10.0.0.1" }]), "");
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({}));
  for (const ip of [
    "192.168.240.0", "192.168.240.1", "192.168.241.255", "192.168.242.2", "10.0.0.128", "10.0.0.130", "10.0.0.131",
    "192.168.240.003", "192.168.240.256", "192.168.240.2 ", "fd00::2", "0.1.2.3", "169.254.1.2", "127.0.0.1", "224.0.0.5",
  ]) {
    assert.ok(deviceIPError(ip, subnets));
    await assert.rejects(saveDeviceIP({ ...current, ip }), SessionError);
  }
  await assert.rejects(loadDeviceIP("ff:ff:ff:ff:ff:ff"), SessionError);
  await assert.rejects(saveDeviceIP({ ...current, subnets: [] }), SessionError);
  await assert.rejects(saveDeviceIP({ ...current, revision: "" }), SessionError);
  assert.equal(api.mock.callCount(), 0);
});

test("读取和修改固定 IP 只提交目标 MAC, 地址和版本, 允许解除旧网段的绑定", async t => {
  const { signal } = new AbortController();
  const writes: unknown[] = [];
  const saved = "b".repeat(32);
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
    return Response.json({ ...body, subnets: [], revision: saved });
  });
  assert.deepEqual(await loadDeviceIP(mac.toUpperCase(), signal), current);
  const updated = { mac, ip: "10.0.0.129", revision: saved, subnets: [] };
  assert.deepEqual(await saveDeviceIP({ ...current, mac: mac.toUpperCase(), ip: updated.ip }), updated);
  assert.deepEqual(await saveDeviceIP({ ...updated, ip: "" }), { ...updated, ip: "" });
  assert.deepEqual(writes, [{ mac, ip: updated.ip, revision }, { mac, ip: "", revision: saved }]);
});

test("固定 IP 冲突只信任目标设备的有效配置, 校验成功回执并处理登录过期和租约错误", async t => {
  const id = "0123456789abcdef";
  const conflict = { status: 412, headers: { "X-Request-ID": id } };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(current, conflict));
  const save = () => saveDeviceIP({ ...current, ip: "192.168.240.99" });
  await assert.rejects(save(), err => err instanceof DeviceIPChanged && err.message.includes(id)
    && err.current.ip === current.ip && err.current.revision === revision && err.current.subnets.length === 2);
  for (const patch of [
    { mac: "02:00:00:00:00:02" }, { ip: null }, { ip: "fd00::1" }, { revision: "bad" }, { subnets: null },
    ...["10.0.0.0/31", "10.0.0.0/0", "10.0.0.0/24/x", "10.0.0.1/24", "10.0.2.0/24"].map(cidr =>
      ({ subnets: [{ cidr, gateway: "10.0.0.1" }] })),
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...current, ...patch }, conflict));
    await assert.rejects(save(), err => err instanceof SessionError && err.status === 0);
  }
  api.mock.mockImplementation(() => Response.json(current));
  await assert.rejects(save(), /响应异常/);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadDeviceIP(mac), null);
  assert.equal(await save(), null);
  for (const [status, expected] of [
    [400, /无效/], [409, /占用/], [416, /网段/], [422, /静态租约/], [423, /待应用/], [424, /恢复/], [503, /重试/],
  ] as const) {
    api.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(save(), expected);
  }
});
