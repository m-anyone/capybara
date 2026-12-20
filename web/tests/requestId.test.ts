import { strict as assert } from "node:assert";
import { test } from "node:test";
import { importConfig } from "../src/api/config.ts";
import { setHostname } from "../src/api/hostname.ts";
import { login, message, responseError, SessionError, validRequestId } from "../src/api/session.ts";
import { runSpeedTest } from "../src/api/speed.ts";
import { loadSetup, setupError, startSetup } from "../src/api/trafficSetup.ts";
import { updateStatus } from "../src/api/update.ts";
import { editWiFi, loadWiFi } from "../src/api/wifi.ts";

const id = "a7be812304cd5f69";
const headers = { "X-Request-ID": id };

test("重启期间被拒绝的配置修改, 服务安装和更新保留操作分类与请求编号", async t => {
  const pending = { ...headers, "X-Capybara-Reboot-Pending": "1" };
  t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 503, headers: pending }));
  for (const [action, send] of [
    ["saveHostname", () => setHostname("new", { hostname: "old", configured: "old" })],
    ["trafficSetup", () => startSetup("missing")],
    ["update", () => updateStatus({ action: "download", version: "1.2.3" })],
  ] as const) {
    await assert.rejects(send(), error => error instanceof SessionError && error.status === 503 && error.action === action
      && message(error) === "路由器正在重启, 请稍后重试 (请求编号 " + id + ")");
  }
});

test("其他错误和导入恢复使用各自的提示", () => {
  for (const [status, action, flag] of [
    [503, "settings", "0"], [503, "update", "1, 1"], [503, "recoverConfig", "1"], [429, "rebootNow", "1"], [412, "saveHosts", "1"],
  ] as const) {
    const response = new Response(null, { status, headers: { ...headers, "X-Capybara-Reboot-Pending": flag } });
    assert.equal(message(responseError(response, action)), message(new SessionError(status, action, id)));
  }
});

test("同一错误保留业务文案和状态, 从对应响应附加请求编号", async t => {
  const mock = t.mock.method(globalThis, "fetch", async () => new Response("internal", { status: 409, headers }));
  const ref = { id: "home", radio: "radio0", ssid: "家", revision: "a".repeat(32) };
  await assert.rejects(editWiFi(ref, "新名称"), error => {
    assert.ok(error instanceof SessionError);
    assert.equal(error.status, 409);
    assert.equal(message(error), message(new SessionError(409, "wifiEdit")) + " (请求编号 " + id + ")");
    return true;
  });
  mock.mock.mockImplementation(() => new Response("internal", { status: 500, headers }));
  await assert.rejects(importConfig(new Blob(["{}"]), "b".repeat(32)), /部分配置回滚失败.*a7be812304cd5f69/);
  mock.mock.mockImplementation(() => new Response(null, { status: 401, headers }));
  await assert.rejects(login("secret"), /密码错误.*a7be812304cd5f69/);
  assert.equal(await loadWiFi(), null);
  // 本地校验失败时, 文案仅包含本次错误.
  await assert.rejects(editWiFi(ref, ""), error => message(error) === message(new SessionError(400, "wifi")));
});

test("空值, 伪造的请求编号和重复响应头沿用本地文案", () => {
  const expected = message(new SessionError(503, "logs"));
  for (const malformed of [null, undefined, true, 123, [id], id + "\n", id + " ", id.slice(1), id.toUpperCase(), id + "a", "z" + id.slice(1)]) {
    assert.equal(validRequestId(malformed), false);
  }
  for (const value of ["", "fake", id.toUpperCase(), id + ", " + id]) {
    const response = new Response("internal", { status: 503, headers: { "X-Request-ID": value } });
    assert.equal(message(responseError(response, "logs")), expected);
  }
});

test("响应内容解析和校验错误保留请求编号", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const data of ["invalid", "{}"]) {
    api.mock.mockImplementation(() => new Response(data, { headers }));
    await assert.rejects(loadWiFi(), error => error instanceof SessionError && error.status === 0
      && message(error) === "WiFi 配置响应格式异常, 请稍后重试 (请求编号 " + id + ")");
  }
});

test("异步安装失败使用任务编号, 轮询响应编号仅用于本次查询失败", async t => {
  const poll = "1234567890abcdef";
  const api = t.mock.method(globalThis, "fetch");
  for (const requestId of [id, "invalid", null, [id]]) {
    api.mock.mockImplementation(() => Response.json({ state: "failed", reason: "install", requestId },
      { headers: { "X-Request-ID": poll } }));
    const result = await loadSetup();
    assert.ok(result);
    const suffix = requestId === id ? " (请求编号 " + id + ")" : "";
    assert.equal(setupError(result.reason, result.requestId), setupError("install") + suffix);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 503, headers: { "X-Request-ID": poll } }));
  await assert.rejects(loadSetup(), /设置暂时不可用.*1234567890abcdef/);
});

test("测速响应异常也带当前请求编号", async t => {
  t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 429, headers }));
  await assert.rejects(runSpeedTest(new AbortController().signal, () => {}), /其他测速请求.*a7be812304cd5f69/);
});

test("合并故障优先展示可检索的日志编号, 异常值回退到本次请求编号", () => {
  const group = "1234567890abcdef";
  for (const value of [group, "invalid"]) {
    const response = new Response(null, { status: 503, headers: { ...headers, "X-Log-Request-ID": value } });
    assert.equal(message(responseError(response)), message(new SessionError(503, "session", value === group ? group : id)));
  }
});
