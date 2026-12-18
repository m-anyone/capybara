import { strict as assert } from "node:assert";
import { test } from "node:test";
import { gzipSync } from "node:zlib";
import { exportOpenWrt, importOpenWrt, previewOpenWrt, type NativePreview } from "../src/api/config.ts";
import { message, SessionError } from "../src/api/session.ts";

const preview: NativePreview = {
  board: "glinet,gl-mt6000", model: "GL.iNet GL-MT6000", target: "mediatek/filogic",
  version: "25.12.0", files: 42,
};
const archive = gzipSync("test backup");
const file = new File([archive], "openwrt.tar.gz", { type: "application/octet-stream" });

test("OpenWrt 备份同源传输原始 gzip, 仅恢复时附加确认头, 均使用 60 秒超时", async t => {
  const signal = new AbortController().signal;
  const timeout = t.mock.method(AbortSignal, "timeout", () => signal);
  const methods: string[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/openwrt-backup");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.signal, signal);
    methods.push(init.method!);
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("X-Capybara-Confirm"), init.method === "PUT" ? "restore-openwrt" : null);
    if (init.method === "GET") {
      assert.equal(init.body, undefined);
      return new Response(archive, { headers: { "Content-Type": "application/gzip" } });
    }
    assert.equal(headers.get("Content-Type"), "application/gzip");
    assert.equal(init.body, file);
    return init.method === "POST" ? Response.json(preview) : new Response(null, { status: 204 });
  });
  const exported = await exportOpenWrt();
  assert.ok(exported instanceof Blob);
  assert.deepEqual(Buffer.from(await exported.arrayBuffer()), archive);
  assert.deepEqual(await previewOpenWrt(file), preview);
  assert.equal(await importOpenWrt(file), true);
  assert.deepEqual(methods, ["GET", "POST", "PUT"]);
  assert.deepEqual(timeout.mock.calls.map(call => call.arguments[0]), [60_000, 60_000, 60_000]);
});

test("原生备份大小上限为 16 MiB, 预检和恢复在上传前拦截超限文件", async t => {
  const limit = new Blob([new Uint8Array(16 * 1024 * 1024)]);
  const oversized = new Blob([limit, "x"]);
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(preview));
  assert.deepEqual(await previewOpenWrt(limit), preview);
  api.mock.mockImplementation(() => new Response(null, { status: 204 }));
  assert.equal(await importOpenWrt(limit), true);
  for (const call of [previewOpenWrt, importOpenWrt]) {
    await assert.rejects(call(oversized), err => err instanceof SessionError && err.status === 413);
  }
  assert.equal(api.mock.callCount(), 2);
});

test("校验原生备份下载类型, 预检设备信息和文件数, 恢复仅接受 204", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(preview));
  await assert.rejects(exportOpenWrt(), SessionError);
  await assert.rejects(importOpenWrt(file), SessionError);
  for (const patch of [
    { board: "" }, { model: " " }, { target: 1 }, { version: "25.12\n" },
    { files: 0 }, { files: 1.5 }, { files: "1" }, { files: null },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...preview, ...patch }));
    await assert.rejects(previewOpenWrt(file), err => err instanceof SessionError && err.status === 0);
  }
});

test("原生备份处理会话过期, 本地提示区分设备兼容性和恢复错误", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await exportOpenWrt(), null);
  assert.equal(await previewOpenWrt(file), null);
  assert.equal(await importOpenWrt(file), null);
  for (const [status, expected] of [
    [400, /备份文件无效/], [409, /不兼容/], [413, /16 MiB/], [500, /请检查系统配置/], [503, /操作失败/],
  ] as const) {
    api.mock.mockImplementation(() => new Response("internal detail", { status }));
    await assert.rejects(importOpenWrt(file), err => {
      assert.ok(err instanceof SessionError);
      assert.equal(err.status, status);
      assert.match(message(err), expected);
      assert.doesNotMatch(message(err), /internal detail/);
      return true;
    });
  }
});
