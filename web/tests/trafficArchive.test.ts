import { strict as assert } from "node:assert";
import { test } from "node:test";
import { message, SessionError } from "../src/api/session.ts";
import { loadTraffic, transferRate } from "../src/api/traffic.ts";
import { archiveAction, archiveError, loadArchiveRepair, startArchiveRepair } from "../src/api/trafficArchive.ts";

const endpoint = "/api/session/traffic-archive";
const revision = "ab".repeat(16);
const issue = { reason: "apply", retrying: true, revision };
const mac = "02:ab:cd:ef:00:01";
const sample = {
  mac, start: "2026-12-18T08:00:00+08:00",
  totals: [1, 3, 7, 30, 90].map(days => ({ upload: 10 * days, download: 20 * days })),
  states: Array(5).fill("ready"),
  storage: { overdueDays: 3, lowSpaceBytes: 0 },
};

test("归档告警独立校验, 保留全部统计周期, 存储提醒和速率采样", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...sample, archiveIssue: { ...issue, detail: "private" } }));
  const before = await loadTraffic(mac);
  assert.deepEqual(before, { ...sample, archiveIssue: issue });
  assert.ok(before);
  for (const archiveIssue of [
    undefined, null, "apply", [], {}, { ...issue, retrying: "yes" }, { ...issue, revision: "bad" },
    ...["", "unsupported", "__proto__", "constructor", ["apply"]].map(reason => ({ ...issue, reason })),
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, archiveIssue }));
    const after = await loadTraffic(mac);
    assert.deepEqual(after, sample);
    assert.ok(after);
    assert.deepEqual(transferRate(before, after, 2000), { upload: 0, download: 0 });
  }
});

test("归档计划异常按原因选择修复或重新检查, 独立校验错误信息和请求编号", async t => {
  const api = t.mock.method(globalThis, "fetch");
  const requestId = "12".repeat(8);
  for (const [reason, hint, button] of [
    ["absent", /缺少.*归档任务/, "修复归档计划"], ["stopped", /未运行/, "修复归档计划"],
    ["disabled", /开机自启/, "修复归档计划"], ["missing", /缺少 cron/, "重新检查"],
    ["conflict", /手动修改.*计划任务/, "重新检查"], ["config", /持久存储路径/, "重新检查"],
    ["unavailable", /读取/, "重新检查"], ["timeout", /超时/, "重新检查"],
    ["apply", /保存或启用归档计划失败/, "修复归档计划"], ["rollback", /恢复原归档计划失败/, "重新检查"],
  ] as const) {
    const status = { state: "failed", reason, requestId };
    api.mock.mockImplementation(() => Response.json({ ...status, detail: "private" }));
    assert.deepEqual(await loadArchiveRepair(), status);
    assert.equal(archiveAction(reason), button);
    assert.match(archiveError(reason), hint);
    assert.equal(archiveError(reason, requestId), archiveError(reason) + " (请求编号 " + requestId + ")");
  }
});

test("查询归档状态使用 GET, 每次修复只提交当前版本并校验 202", async t => {
  const { signal } = new AbortController();
  const api = t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, endpoint);
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      assert.equal(init.body, undefined);
      return Response.json({ state: "idle", reason: "" });
    }
    assert.equal(init.method, "POST");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { expected: revision });
    return Response.json({ state: "running", reason: "" }, { status: 202 });
  });
  assert.deepEqual(await loadArchiveRepair(signal), { state: "idle", reason: "" });
  await assert.rejects(startArchiveRepair("bad"), SessionError);
  assert.deepEqual(await startArchiveRepair(revision), { state: "running", reason: "" });
  assert.equal(api.mock.callCount(), 2);
  for (const state of ["running", "changed", "success"]) {
    api.mock.mockImplementation(() => Response.json({ state, reason: "" }));
    assert.deepEqual(await loadArchiveRepair(), { state, reason: "" });
  }
  await assert.rejects(startArchiveRepair(revision), SessionError);
});

test("归档修复处理登录过期和重启保护, 拒绝其他服务的错误码", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadArchiveRepair(), null);
  assert.equal(await startArchiveRepair(revision), null);
  api.mock.mockImplementation(() => new Response(null, { status: 503, headers: { "X-Capybara-Reboot-Pending": "1" } }));
  await assert.rejects(startArchiveRepair(revision), err => err instanceof SessionError && message(err) === "路由器正在重启, 请稍后重试");
  for (const invalid of [null, { state: "failed", reason: "install" }, { state: "other", reason: "" }]) {
    api.mock.mockImplementation(() => Response.json(invalid));
    await assert.rejects(loadArchiveRepair(), err => err instanceof SessionError && err.status === 0);
  }
});
