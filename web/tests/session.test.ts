import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadHostname, setHostname, type HostnameSnapshot } from "../src/api/hostname.ts";
import {
  currentSession, login, logout, message, type Session, SessionError, validHostname,
} from "../src/api/session.ts";

const session: Session = {
  user: "root",
  system: {
    hostname: "OpenWrt", model: "Test", version: "25.12",
    kernel: "6.12", target: "armsr/armv8", uptime: 40, cpuUsage: 12.5, cpuCores: 2,
    memoryTotal: 1024, memoryFree: 512, memoryAvailable: 720,
    lan: { up: true, address: "192.168.1.1", protocol: "static", device: "br-lan", uptime: 35 },
    wan: { up: false, address: "", protocol: "dhcp", device: "eth1", uptime: 0 },
  },
};

test("登录只发送 JSON 密码并保留前后空格", async t => {
  const password = ' a "测试" b ';
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.ok(init.signal instanceof AbortSignal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.deepEqual(JSON.parse(String(init.body)), { password });
    return Response.json(session);
  });
  assert.deepEqual(await login(password), session);
});

test("恢复有效会话和处理会话过期", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(session));
  assert.deepEqual(await currentSession(), session);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await currentSession(), null);
});

test("登录错误采取本地提示", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const [status, reason] of [[401, /密码错误/], [429, /频繁/], [503, /OpenWrt/]] as const) {
    api.mock.mockImplementation(() => new Response("unexpected detail", { status }));
    await assert.rejects(login("abc"), (error: unknown) => {
      assert.ok(error instanceof SessionError);
      assert.match(message(error), reason);
      assert.doesNotMatch(message(error), /unexpected detail/);
      return true;
    });
  }
});

test("退出会话携带写请求标记并处理空响应", async t => {
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session");
    assert.equal(init.method, "DELETE");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.equal(init.body, undefined);
    return new Response(null, { status: 204 });
  });
  await logout();
});

test("登出请求失败时报告错误", async t => {
  t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 503 }));
  await assert.rejects(logout(), SessionError);
});

const expected = { hostname: "router.local", configured: "" };

test("读取设备名原样保留旧值和未设置的持久名, 只接受完整的两份名称", async t => {
  const { signal } = new AbortController();
  const api = t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session/hostname");
    assert.equal(init.method, "GET");
    assert.equal(init.signal, signal);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    return Response.json(expected);
  });
  assert.deepEqual(await loadHostname(signal), expected);
  const boundary = { hostname: "a".repeat(64), configured: "路".repeat(84) + "a" };
  api.mock.mockImplementation(() => Response.json(boundary));
  assert.deepEqual(await loadHostname(), boundary);
  for (const snapshot of [null, {}, { hostname: "a" }, { ...expected, hostname: "" }, { ...expected, hostname: "a".repeat(65) },
    { ...expected, configured: boundary.configured + "b" }, { ...expected, hostname: "\u0080" },
    { ...expected, hostname: "x\n" }, { ...expected, configured: "x\t" }, { ...expected, configured: null }]) {
    api.mock.mockImplementation(() => Response.json(snapshot));
    await assert.rejects(loadHostname(), /重新加载/);
    const count = api.mock.callCount();
    await assert.rejects(setHostname("router", snapshot as HostnameSnapshot), /名称格式无效/);
    assert.equal(api.mock.callCount(), count);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadHostname(), null);
});

test("设备名限 1 至 63 个 ASCII 字母数字或内部连字符", async t => {
  for (const name of ["a", "9", "My--Router-2", "A".repeat(63)]) {
    assert.equal(validHostname(name), true);
  }
  const api = t.mock.method(globalThis, "fetch");
  for (const name of ["", "a".repeat(64), "-net", "net-", "a.b", "路由器", "n_et", " net", "net\n", "n\ret"]) {
    assert.equal(validHostname(name), false);
    await assert.rejects(setHostname(name, expected), /名称格式无效/);
  }
  assert.equal(api.mock.callCount(), 0);
});

test("保存设备名携带原始运行名和持久名, 预留 65 秒用于恢复, 保存及回读", async t => {
  const hostname = "My-Router";
  const saved = { ...session, system: { ...session.system, hostname } };
  const timeout = t.mock.method(AbortSignal, "timeout");
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session/hostname");
    assert.equal(init.method, "PUT");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.ok(init.signal instanceof AbortSignal);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.deepEqual(JSON.parse(String(init.body)), { hostname, expectedHostname: expected.hostname, expectedConfigured: "" });
    assert.equal(init.signal, timeout.mock.calls[0].result);
    return Response.json(saved);
  });
  assert.deepEqual(await setHostname(hostname, expected), saved);
  assert.deepEqual(timeout.mock.calls[0].arguments, [65_000]);
});

test("保存设备名时处理会话过期, 校验错误与服务异常", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  const save = () => setHostname("router", expected);
  assert.equal(await save(), null);
  for (const [status, reason] of [[400, /名称格式无效/], [409, /待确认/], [412, /重新加载/],
    [423, /待应用/], [503, /保存失败/], [504, /待确认/]] as const) {
    api.mock.mockImplementation(() => new Response(null, { status }));
    await assert.rejects(save(), reason);
  }
  api.mock.mockImplementation(() => Response.json(session));
  await assert.rejects(save(), /重新加载/);
  for (const bad of [new Response("{"), Response.json({ user: "root", system: {} })]) {
    api.mock.mockImplementation(() => bad);
    await assert.rejects(save(), /待确认/);
  }
  api.mock.mockImplementation(() => { throw new TypeError("network"); });
  await assert.rejects(save(), /待确认/);
});
