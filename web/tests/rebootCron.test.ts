import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadPlan, savePlan, type SavedPlan } from "../src/api/reboot.ts";
import { nextReboot, planAction } from "../src/reboot/plan.ts";

const plan = { enabled: true, time: "04:00", days: [1, 7] };
const saved: SavedPlan = { ...plan, routerTime: "2026-12-18T15:20:17+08:00" };

test("cron 异常时暂停下次重启预览, 支持显式修复及停用", () => {
  const clock = new Date("2026-12-18T15:20:17Z");
  assert.ok(nextReboot(saved, clock));
  assert.equal(planAction(saved, saved), null);
  assert.equal(planAction(saved, { ...plan, time: "03:00" }, true), "确认保存");
  assert.equal(planAction({ ...saved, cronIssue: "stopped" }, { ...plan, time: "03:00" }, true), "保存并启动 cron");
  for (const [cronIssue, action] of [
    ["stopped", "启动并启用 cron"], ["pending", "重试迁移"], ["missing", "重试"],
  ] as const) {
    const issue = { ...saved, cronIssue };
    assert.equal(nextReboot(issue, clock), null);
    assert.equal(planAction(issue, issue), action);
    assert.equal(planAction(issue, { ...plan, enabled: false }), "保存");
  }
  const paused = { ...saved, enabled: false, cronIssue: "pending" } as const;
  assert.equal(planAction(paused, paused), "重试迁移");
});

test("读取仅报告 cron 状态, 用户确认后原样提交计划字段并恢复", async t => {
  for (const cronIssue of ["stopped", "pending", "missing"] as const) {
    const issue = { ...saved, cronIssue };
    const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
      assert.equal(url, "/api/session/reboot-plan");
      if (init.method === "GET") return Response.json(issue);
      assert.equal(init.method, "PUT");
      assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
      assert.deepEqual(JSON.parse(String(init.body)), { ...plan, expected: plan });
      return Response.json(saved);
    });
    assert.deepEqual(await loadPlan(), issue);
    assert.equal(api.mock.callCount(), 1);
    assert.deepEqual(await savePlan(issue, issue), saved);
    assert.equal(api.mock.callCount(), 2);
    api.mock.restore();
  }
});

test("拒绝未知 cron 状态, 服务故障和重试保留请求编号", async t => {
  const api = t.mock.method(globalThis, "fetch");
  const id = "0acbdab47e5121cd";
  const headers = { "X-Request-ID": id };
  for (const cronIssue of [null, "unsafe", "", 1, ["pending"]]) {
    api.mock.mockImplementation(() => Response.json({ ...saved, cronIssue }, { headers }));
    await assert.rejects(loadPlan(), /响应格式异常.*0acbdab47e5121cd/);
  }
  for (const [status, description] of [
    [409, /\/etc\/crontabs\/root/], [424, /BusyBox crond/], [500, /回滚失败/], [503, /OpenWrt/],
  ] as const) {
    api.mock.mockImplementation(() => new Response("private", { status, headers }));
    await assert.rejects(savePlan({ ...plan }, saved), (err: Error) => {
      assert.match(err.message, description);
      assert.ok(err.message.includes(id));
      assert.ok(!err.message.includes("private"));
      return true;
    });
  }
  api.mock.mockImplementation(() => Response.json(saved));
  assert.deepEqual(await savePlan(plan, saved), saved);
});
