import { strict as assert } from "node:assert";
import { test } from "node:test";
import { setHostname } from "../src/api/hostname.ts";
import { saveHosts } from "../src/api/hosts.ts";
import { loadPlan, savePlan } from "../src/api/reboot.ts";
import { message, SessionError } from "../src/api/session.ts";
import { setTimezone } from "../src/api/timezone.ts";

const plan = { enabled: true, time: "04:00", days: [1, 7] };
const id = "0123456789abcdef";
const headers = { "X-Capybara-Import-Pending": "1", "X-Request-ID": id };

test("四项系统配置待恢复时显示重试提示和请求编号, 等待用户再次保存", async t => {
  const api = t.mock.method(globalThis, "fetch", async (_: string, _init: RequestInit) =>
    new Response("internal", { status: 503, headers }));
  for (const save of [
    () => setHostname("Office", { hostname: "Old", configured: "Old" }),
    () => saveHosts({ hosts: [], revision: "a".repeat(32) }),
    () => setTimezone("UTC", "a".repeat(32)),
    () => savePlan({ ...plan, enabled: false }, plan),
  ]) {
    await assert.rejects(save(), (error: unknown) => {
      assert.ok(error instanceof SessionError);
      assert.equal(error.status, 503);
      assert.equal(message(error), `上次导入的这项配置仍待恢复, 请稍后重试 (请求编号 ${id})`);
      return true;
    });
    assert.deepEqual(api.mock.calls.map(call => call.arguments[1].method), ["PUT"]);
    api.mock.resetCalls();
  }
});

test("待恢复提示仅适用于带标记的 503 保存响应", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 503, headers }));
  await assert.rejects(loadPlan(), /重启计划操作失败/);
  api.mock.mockImplementation(() => new Response(null, { status: 503, headers: { "X-Capybara-Import-Pending": "0" } }));
  await assert.rejects(setTimezone("UTC", "a".repeat(32)), /时区保存失败/);
  api.mock.mockImplementation(() => new Response(null, { status: 409, headers }));
  await assert.rejects(setTimezone("UTC", "a".repeat(32)), /cron 服务/);
});
