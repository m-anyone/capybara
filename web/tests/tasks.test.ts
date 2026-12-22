import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadTasks, taskRequest, type Plan, type Snapshot } from "../src/api/tasks.ts";
import { changed, definition, edit, problem } from "../src/tasks/draft.ts";
import { decode, describe, encode, newRule, ruleProblem, toggle } from "../src/tasks/plans.ts";

const snapshot: Snapshot = {
  time: 1797918000, timezone: "Asia/Shanghai", interpreters: ["sh"], tasks: [],
};

test("各类定时计划可以往返转换, 一周从周一开始, 周日对应 0", () => {
  const examples: [Plan["kind"], string, string][] = [
    ["step", "*/15 * * * *", "每 15 分钟"], ["hour", "9 * * * *", "每小时第 9 分钟"],
    ["daily", "0 8 * * *", "每天 08:00"], ["week", "10 13 * * 6,0", "周末 13:10"],
    ["month", "55 0 31 * *", "每月 31 日 00:55"], ["cron", "0 8,17 * * 1-5", "0 8,17 * * 1-5"],
  ];
  for (const [kind, cron, text] of examples) {
    const plan = { kind, cron, enabled: false };
    assert.deepEqual(encode(decode(plan)), plan);
    assert.equal(describe(plan), text);
  }
  assert.deepEqual(toggle([6, 0], 1), [1, 6, 0]);
  assert.deepEqual(toggle([6, 0], 0), [6]);
  assert.equal(decode({ enabled: true, kind: "daily", cron: "0 8,9 * * *" }).kind, "cron");
  assert.match(ruleProblem([{ ...newRule(), kind: "week", days: [] }]), /选择星期/);
  assert.match(ruleProblem([{ ...newRule(), kind: "cron", cron: "2 * * *" }]), /5 个字段/);
  assert.match(ruleProblem(Array(33).fill(newRule())), /32 条/);
});

test("手动任务默认 sh 和 10 分钟, 草稿校验字节数, 解释器和运行上限", () => {
  const draft = edit(snapshot.timezone);
  const fields = { ...draft.fields, name: " 运行检查 ", code: "df -h /" };
  assert.equal(changed(draft), false);
  assert.equal(changed({ ...draft, fields }), true);
  assert.deepEqual(definition({ ...draft, fields }), {
    name: "运行检查", timeout: 10, code: "df -h /", interpreter: "sh", plans: [],
    id: "", revision: "", timezone: "Asia/Shanghai",
  });
  assert.equal(problem(fields, snapshot), "");
  assert.match(problem({ ...fields, code: "中文".repeat(11000) }, snapshot), /64 KiB/);
  assert.match(problem({ ...fields, interpreter: "bash" }, snapshot), /解释器/);
  for (const timeout of ["0", "1.5", "1441", ""]) assert.match(problem({ ...fields, timeout }, snapshot), /1440/);
});

test("任务列表和操作使用同源请求, 版本过期后保留编号并交给用户重新确认", async t => {
  const target = { id: "a".repeat(32), revision: "b".repeat(64) };
  const mock = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    if (init.method === "GET") {
      assert.equal(url, "/api/session/tasks");
      return Response.json(snapshot);
    }
    assert.equal(init.method, "POST");
    assert.equal(url, "/api/session/tasks/run");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), target);
    return new Response("private", { status: 412, headers: { "X-Request-ID": "a".repeat(16) } });
  });
  const signal = new AbortController().signal;
  assert.deepEqual(await loadTasks(signal), snapshot);
  await assert.rejects(taskRequest("run", target), /重新确认.*aaaaaaaaaaaaaaaa/);
  assert.equal(mock.mock.callCount(), 2);
  mock.mock.mockImplementation(async () => Response.json({ ...snapshot, tasks: [null] }));
  await assert.rejects(loadTasks(signal), /响应异常/);
  mock.mock.mockImplementation(async () => new Response(null, { status: 401 }));
  assert.equal(await taskRequest("history", { id: "" }), null);
  assert.equal(await loadTasks(signal), null);
});
