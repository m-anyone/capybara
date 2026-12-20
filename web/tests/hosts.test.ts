import { strict as assert } from "node:assert";
import { test } from "node:test";
import { hostError, loadHosts, normalizeHost, saveHosts } from "../src/api/hosts.ts";
import { message, SessionError } from "../src/api/session.ts";

const v4 = { name: "Router.LAN.", ip: "192.168.1.1" };
const v6 = { name: "router.lan", ip: "2001:0DB8::0001" };
const expected = [{ name: "router.lan", ip: v4.ip }, { name: "router.lan", ip: "2001:db8::1" }];
const revision = "a".repeat(32);

test("主机名和域名按 ASCII 标签校验, 忽略大小写和单个尾点", () => {
  const max = ["a".repeat(63), "b".repeat(63), "c".repeat(63), "d".repeat(61)].join(".");
  for (const name of ["a", "X-1", "1abc", "10.Router.", max + "."]) {
    assert.equal(hostError({ ...v4, name }, []), "");
  }
  for (const name of ["", ".", "-a", "a-", "a..b", ".abc", "abc..", "a_b", "a lan", "a\n", "K", "路由器",
    "*.lan", "a.123", "123", "1.2.3.4", "http://example.lan", "x".repeat(64), max + "d"]) {
    assert.ok(hostError({ ...v4, name }, []), name);
  }
  assert.deepEqual(normalizeHost(v4), expected[0]);
  assert.deepEqual(normalizeHost(v6), expected[1]);
});

test("IPv4 与 IPv6 保留全零与普通嵌入地址, 排除简写 IPv4, CIDR, 作用域与映射地址", () => {
  for (const ip of ["0.0.0.0", "255.255.255.255", "::", "::1", "::ffff:0:0:0", "64:ff9b::192.0.2.1"]) {
    assert.equal(hostError({ ...v4, ip }, []), "", ip);
  }
  for (const ip of ["", "0", "127.1", "017.0.0.1", "0xff.0.0.1", "256.0.0.1", " 127.0.0.1", "127.0.0.1\n",
    "10.0.0.1/24", "[::1]", "2001:db8::/64", "fe80::1%eth0", "1::2::3", "::ffff:192.168.1.1",
    "::ffff:0:0", "0:0:0:0:0:FFFF:000A:abcd"]) {
    assert.match(hostError({ ...v4, ip }, []), /IPv4/, ip);
  }
});

test("一个域名可同时配置一条 IPv4 和一条 IPv6, 整表最多 256 条", async t => {
  assert.equal(hostError(v4, [v6]), "");
  assert.match(hostError(v4, [{ ...expected[0], ip: "10.0.0.1" }]), /IPv4/);
  assert.match(hostError(v6, [{ ...expected[1], ip: "::" }]), /IPv6/);
  const full = Array.from({ length: 256 }, (_, i) => ({ name: "r" + i, ip: v4.ip }));
  assert.match(hostError(v4, full), /256/);
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ hosts: full, revision }));
  for (const hosts of [[...full, v4], [v4, expected[0]], [v6, expected[1]], [{ ...v4, name: "*.lan" }]]) {
    await assert.rejects(saveHosts({ hosts, revision }), SessionError);
  }
  assert.equal(api.mock.callCount(), 0);
  assert.deepEqual(await saveHosts({ hosts: full, revision }), { hosts: full, revision });
});

test("同源读取支持取消, PUT 携带读取时的版本和规范化记录, 清空列表使用保存后返回的版本", async t => {
  const { signal } = new AbortController();
  const updated = "b".repeat(32);
  t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, "/api/session/hosts");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    if (init.method === "GET") {
      assert.equal(init.signal, signal);
      assert.equal(init.body, undefined);
      return Response.json({ hosts: [], revision });
    }
    assert.equal(init.method, "PUT");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("Content-Type"), "application/json");
    const body = JSON.parse(String(init.body));
    assert.deepEqual(body, body.hosts.length ? { hosts: expected, revision } : { hosts: [], revision: updated });
    return Response.json({ hosts: body.hosts, revision: body.hosts.length ? updated : revision });
  });
  const initial = await loadHosts(signal);
  assert.deepEqual(initial, { hosts: [], revision });
  const extra = { ...v4, extra: true };
  const saved = await saveHosts({ hosts: [extra, v6], revision: initial.revision });
  assert.deepEqual(saved, { hosts: expected, revision: updated });
  assert.deepEqual(await saveHosts({ hosts: [], revision: saved.revision }), initial);
});

test("保存 Host 为导入恢复和 DNS 重载预留时间, 读取沿用默认期限", async t => {
  const timeout = t.mock.method(AbortSignal, "timeout");
  const api = t.mock.method(globalThis, "fetch", async (_: string, _init: RequestInit) =>
    Response.json({ hosts: expected, revision }));
  await saveHosts({ hosts: expected, revision });
  await loadHosts();
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), [65_000, 15_000]);
  for (const [i, call] of api.mock.calls.entries()) {
    assert.equal(call.arguments[1].signal, timeout.mock.calls[i].result);
  }
});

test("缺失或无效版本会阻止保存, 读取及保存响应都需要返回有效版本", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ hosts: [] }));
  for (const invalid of [undefined, null, "", "x".repeat(32), "a".repeat(31), revision + "0", [revision]]) {
    const count = api.mock.callCount();
    await assert.rejects(saveHosts({ hosts: [], revision: invalid as string }), SessionError);
    assert.equal(api.mock.callCount(), count);
    api.mock.mockImplementation(() => Response.json({ hosts: [], revision: invalid }));
    await assert.rejects(loadHosts(), SessionError);
    await assert.rejects(saveHosts({ hosts: [], revision }), SessionError);
  }
});

test("处理主机记录读取和保存时的过期会话, 冲突, 服务异常及无效响应", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadHosts(), null);
  assert.equal(await saveHosts({ hosts: [v4], revision }), null);
  for (const [status, reason] of [[400, /无效/], [409, /冲突/], [412, /重新加载/], [423, /待应用的 DHCP/], [503, /保存失败/]] as const) {
    api.mock.mockImplementation(() => new Response("internal detail", { status }));
    await assert.rejects(saveHosts({ hosts: [v4], revision }), error => reason.test(message(error)) && !message(error).includes("detail"));
  }
  await assert.rejects(loadHosts(), /加载失败/);
  for (const hosts of [null, [null], ["bad"], [v4, v4], [{ ...v6, ip: "a:b" }]]) {
    api.mock.mockImplementation(() => Response.json({ hosts, revision }));
    await assert.rejects(loadHosts(), SessionError);
  }
});
