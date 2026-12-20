import { strict as assert } from "node:assert";
import { test, type TestContext } from "node:test";
import { setImmediate } from "node:timers/promises";
import { createRefresh, initialStatus } from "../src/status/refresh.ts";

function setup(t: TestContext) {
  const page = Object.assign(new EventTarget(), { hidden: false });
  const storage = new Map<string, string>();
  const browser = { document: page, localStorage: {
    getItem: (name: string) => storage.get(name) ?? null,
    setItem: (name: string, value: string) => storage.set(name, value),
  }};
  const original = Object.getOwnPropertyDescriptors(globalThis);
  for (const [key, value] of Object.entries(browser)) {
    Object.defineProperty(globalThis, key, { value, configurable: true });
  }
  t.mock.timers.enable({ apis: ["setInterval", "setTimeout"] });
  const session = { user: "root", system: { hostname: "OpenWrt" } };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(session));
  const state = initialStatus();
  const changes: unknown[] = [];
  const service = createRefresh(state.auto, value => changes.push(value), patch => Object.assign(state, patch));
  const stop = service.start();
  t.after(() => {
    stop();
    for (const key of Object.keys(browser)) {
      if (original[key]) Object.defineProperty(globalThis, key, original[key]);
      else Reflect.deleteProperty(globalThis, key);
    }
  });
  return { service, stop, state, api, changes, page };
}

test("默认每 5 秒刷新, 后台暂停并在返回前台时立即刷新", async t => {
  const { page, api, state, changes, stop } = setup(t);
  assert.equal(state.auto, true);
  t.mock.timers.tick(4999);
  assert.equal(api.mock.callCount(), 0);
  t.mock.timers.tick(1);
  assert.equal(state.refreshing, true);
  await setImmediate();
  t.mock.timers.tick(600);
  assert.equal(state.refreshing, false);
  assert.equal(changes.length, 1);
  page.hidden = true;
  page.dispatchEvent(new Event("visibilitychange"));
  t.mock.timers.tick(15_000);
  assert.equal(api.mock.callCount(), 1);
  page.hidden = false;
  page.dispatchEvent(new Event("visibilitychange"));
  assert.equal(api.mock.callCount(), 2);
  stop();
  await setImmediate();
  assert.equal(changes.length, 1);
});

test("关闭后记住偏好并支持手动刷新, 重新启用时立即请求", async t => {
  const { service, api, state } = setup(t);
  service.setAuto(false);
  assert.equal(initialStatus().auto, false);
  t.mock.timers.tick(10_000);
  assert.equal(api.mock.callCount(), 0);
  const result = service.refresh();
  assert.equal(state.refreshing, true);
  await result;
  assert.equal(state.refreshing, true);
  t.mock.timers.tick(600);
  assert.equal(state.refreshing, false);
  assert.equal(api.mock.callCount(), 1);
  service.setAuto(true);
  assert.equal(initialStatus().auto, true);
  assert.equal(api.mock.callCount(), 2);
});

test("慢请求期间跳过轮询, 退出后丢弃旧响应", async t => {
  const { service, api, state, changes } = setup(t);
  const delayed = Promise.withResolvers<Response>();
  api.mock.mockImplementationOnce(() => delayed.promise);
  t.mock.timers.tick(10_000);
  assert.equal(api.mock.callCount(), 1);
  const result = service.signOut();
  assert.equal(state.signingOut, true);
  await result;
  delayed.resolve(Response.json({ user: "root", system: {} }));
  await setImmediate();
  assert.deepEqual(changes, [null]);
});

test("连接失败后继续轮询, 会话过期时停止刷新", async t => {
  const { service, api, state, changes } = setup(t);
  api.mock.mockImplementationOnce(() => new Response(null, { status: 503 }));
  await service.refresh();
  assert.match(state.error, /OpenWrt/);
  t.mock.timers.tick(5_000);
  await setImmediate();
  assert.equal(state.error, "");
  api.mock.mockImplementationOnce(() => new Response(null, { status: 401 }));
  await service.refresh();
  t.mock.timers.tick(10_000);
  assert.equal(changes.at(-1), null);
  assert.equal(api.mock.callCount(), 3);
});

test("关闭正在请求的自动刷新时清除刷新指示, 丢弃迟到的结果", async t => {
  const { api, service, state, changes } = setup(t);
  const delayed = Promise.withResolvers<Response>();
  api.mock.mockImplementationOnce(() => delayed.promise);
  t.mock.timers.tick(5_000);
  assert.equal(state.refreshing, true);
  service.setAuto(false);
  assert.equal(state.refreshing, false);
  delayed.resolve(Response.json({ user: "root", system: {} }));
  await setImmediate();
  assert.deepEqual(changes, []);
});

const original = { hostname: "OpenWrt", configured: "OpenWrt" };

test("保存设备名时跳过轮询, 保存前发出的响应保持失效", async t => {
  const { service, api, state, changes } = setup(t);
  const poll = Promise.withResolvers<Response>();
  const write = Promise.withResolvers<Response>();
  api.mock.mockImplementationOnce(() => poll.promise);
  api.mock.mockImplementationOnce(() => write.promise, 1);
  t.mock.timers.tick(5_000);
  const pending = service.rename("router-a", original);
  t.mock.timers.tick(5_000);
  assert.equal(api.mock.callCount(), 2);
  assert.equal(state.refreshing, false);
  const saved = { user: "root", system: { hostname: "router-a" } };
  write.resolve(Response.json(saved));
  await pending;
  poll.resolve(Response.json({ user: "root", system: { hostname: "router-b" } }));
  await setImmediate();
  assert.deepEqual(changes, [saved]);
  t.mock.timers.tick(5_000);
  assert.equal(api.mock.callCount(), 3);
});

test("保存失败将原因交给弹窗, 会话过期则返回登录页", async t => {
  const { service, api, state, changes } = setup(t);
  api.mock.mockImplementationOnce(() => new Response(null, { status: 503 }));
  await assert.rejects(service.rename("router-a", original), /保存失败/);
  assert.equal(state.error, "");
  api.mock.mockImplementationOnce(() => new Response(null, { status: 401 }));
  await service.rename("router-a", original);
  assert.deepEqual(changes, [null]);
});

test("离开状态页暂停轮询, 仅在启用自动刷新时返回即更新", async t => {
  const { service, state, api, changes } = setup(t);
  t.mock.timers.tick(5_000);
  service.setVisible(false);
  t.mock.timers.tick(25_000);
  await setImmediate();
  assert.equal(changes.length, 0);
  assert.equal(api.mock.callCount(), 1);
  assert.equal(state.auto, true);
  assert.equal(state.refreshing, false);
  service.setVisible(true);
  assert.equal(api.mock.callCount(), 2);
  await setImmediate();
  service.setAuto(false);
  service.setVisible(false);
  service.setVisible(true);
  t.mock.timers.tick(10_000);
  assert.equal(api.mock.callCount(), 2);
});
