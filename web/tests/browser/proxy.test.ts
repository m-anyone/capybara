import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const state = proxyState();
  const writes: unknown[] = [];
  await page.route("**/api/session/proxy", route => {
    const req = route.request();
    if (req.method() === "POST") {
      const body = req.postDataJSON();
      writes.push(body);
      if (body.action === "subscription") {
        // 订阅地址只在提交时写入, 返回列表仅含公开元数据和新的版本.
        const { name, autoUpdate } = body;
        const revision = writes.length.toString(16).padStart(32, "0");
        const existing = state.subscriptions.find(sub => sub.id === body.id);
        if (existing) Object.assign(existing, { name, autoUpdate, revision });
        else state.subscriptions.push({ id: "created", name, autoUpdate, revision, nodes: [] });
      }
      if (body.action === "device") {
        if (body.revision !== (state.devices[0]?.revision ?? "")) return route.fulfill({ status: 412 });
        state.devices = body.mode === "direct" ? [] : [{ ...body, revision: "d".repeat(32) }];
      }
    }
    return route.fulfill({ json: state });
  });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  // Select 浮层离场动画也会短暂保留 dialog 角色, 单独等待编辑表单关闭.
  const dialog = page.locator(".modal__dialog:not(.device-dialog)");
  async function layout() {
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1));
    assert.ok(await page.locator(".proxy-card, .modal__dialog, .modal__body").evaluateAll(
      items => items.every(el => el.scrollWidth <= el.clientWidth + 1)));
  }
  async function visit(key: string) {
    await page.evaluate(k => { location.hash = k; }, key);
  }
  return { page, button, dialog, state, writes, visit, layout };
}

for (const width of [320, 1280]) {
  test(width + "px 主动检查 Mihomo 更新, 确认后下载, 失败重试并保留启停状态", async t => {
    const { page, state, button, dialog, visit, layout, writes } = await open(t, width);
    const { service } = state;
    service.running = service.enabled = width === 1280;
    service.size = 20 * 1024 * 1024;
    const revision = service.revision;
    const packageRevision = "a".repeat(32);
    const kernel = page.locator(".proxy-card").filter({ hasText: "Mihomo 内核" });
    await page.route("**/api/session/proxy", route => {
      if (route.request().method() !== "POST") return route.fallback();
      const command = route.request().postDataJSON();
      writes.push(command);
      state.task = command.action === "check-update" ? { state: "running", action: command.action }
        : { state: "running", action: command.action, downloaded: service.size / 2 };
      return route.fulfill({ status: 202, json: state });
    });
    await visit("proxy");
    const actions = kernel.getByRole("group", { name: "内核操作", exact: true });
    const row = await Promise.all(["检查更新", "手动上传", "卸载内核"].map(name =>
      actions.getByRole("button", { name, exact: true }).evaluate(button => {
        const { left, right, top, height } = button.getBoundingClientRect();
        return { left, right, center: top + height / 2 };
      })));
    assert.ok(row.every((b, i) => Math.abs(b.center - row[0].center) <= 1 && (!i || row[i - 1].right <= b.left)));
    await layout();
    await button("卸载内核").tap();
    await dialog.getByRole("heading", { name: "卸载内核" }).waitFor();
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(writes.length, 0);
    assert.equal(await button("更新内核").count(), 0);
    await button("检查更新").tap();
    await kernel.getByText("正在检查").waitFor();
    assert.ok(await button("手动上传").isDisabled());
    service.packageRevision = packageRevision;
    service.latest = service.recommended = "v1.20.0";
    service.downloadUrl = service.downloadUrl.replaceAll(service.version, service.latest);
    state.task = { state: "success", action: "check-update" };
    await kernel.getByText("可更新至 v1.20.0 · 20 MiB").waitFor();
    assert.equal(await kernel.getByRole("link", { name: /下载 mihomo/ }).getAttribute("href"), service.downloadUrl);
    await layout();
    await page.getByLabel("Mihomo 安装包").setInputFiles({ name: "mihomo.gz", mimeType: "application/gzip", buffer: Buffer.from("archive") });
    await dialog.getByText(/从 v1.19.35 更新至 v1.20.0/).waitFor();
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    await button("更新内核").tap();
    await dialog.getByText(/从 v1.19.35 更新至 v1.20.0/).waitFor();
    await dialog.getByText(service.enabled ? /重启代理服务/ : /代理保持停用/).waitFor();
    assert.deepEqual(writes, [{ action: "check-update", revision }]);
    await layout();
    await button("确认").tap();
    await kernel.getByText("50%", { exact: true }).waitFor();
    await page.getByText("更新中", { exact: true }).waitFor();
    assert.ok(await button("检查更新").isDisabled());
    await layout();
    state.task = { state: "failed", action: "update", reason: "内核下载失败" };
    await kernel.getByText("内核下载失败").waitFor();
    await button("重试更新").tap();
    await button("确认").tap();
    await kernel.getByText("50%", { exact: true }).waitFor();
    service.version = service.recommended;
    service.rollback = true;
    state.task = { state: "success", action: "update" };
    await kernel.getByText("更新成功").waitFor();
    await kernel.getByText("当前版本 v1.20.0").waitFor();
    await page.getByText(service.enabled ? "运行中" : "已停用").waitFor();
    await button("回退内核").waitFor();
    assert.equal(await button("更新内核").count(), 0);
    assert.deepEqual(writes.slice(1), Array(2).fill({ action: "update", revision: packageRevision }));
    await layout();
  });

  test(width + "px 内核卡片显示下载百分比和容量, 刷新后接续进度, 安装期间显示当前步骤", async t => {
    const { page, state, button, visit, layout } = await open(t, width);
    state.service.installed = state.service.running = state.service.enabled = false;
    state.service.size = 20 * 1024 * 1024;
    const kernel = page.locator(".proxy-card").filter({ hasText: "Mihomo 内核" });
    const bar = kernel.getByRole("progressbar");
    await page.route("**/api/session/proxy", route => {
      if (route.request().method() !== "POST") return route.fallback();
      state.task = { state: "running", action: "install", downloaded: 0 };
      return route.fulfill({ status: 202, json: state });
    });
    await visit("proxy");
    await button("安装并启用").tap();
    await bar.getByText("0%", { exact: true }).waitFor();
    state.task.downloaded = 12 * 1024 * 1024;
    await bar.getByText("60%", { exact: true }).waitFor();
    assert.equal(await bar.getAttribute("aria-valuenow"), "60");
    await kernel.getByText("12 MiB / 20 MiB").waitFor();
    assert.ok(await button("手动上传").isDisabled());
    await layout();
    await page.reload();
    await bar.getByText("60%", { exact: true }).waitFor();
    state.task.downloaded = state.service.size;
    await bar.getByText("100%", { exact: true }).waitFor();
    await layout();

    state.task = { state: "running", action: "install", progress: "正在检查并安装代理组件" };
    await bar.getByText(state.task.progress).waitFor();
    assert.equal(await bar.getAttribute("aria-valuenow"), null);
    assert.equal(await page.getByText(/100%/).count(), 0);
    state.task = { state: "success", action: "install" };
    state.service.installed = state.service.running = state.service.enabled = true;
    await page.getByText("运行中").waitFor();
    assert.equal(await bar.count(), 0);
  });

  test(width + "px 添加和更换 Basic Auth 订阅地址时保留编码, 编辑留空沿用已保存的地址", async t => {
    const { page, button, dialog, writes, visit, layout } = await open(t, width);
    await visit("proxy-subscriptions");
    await button("添加订阅").tap();
    await dialog.getByText(/支持 HTTP Basic Auth, 建议使用 HTTPS/).waitFor();
    await dialog.getByText("https://user:password@example.com/sub").waitFor();
    const url = "https://first%40user:p%40ss%3Aword%2F%25@example.org/sub?token=ab%2Bc";
    const replacement = "https://second%2Buser:s%23cr%3Ft@example.org/list";
    const address = dialog.getByLabel("订阅地址");
    const name = "认证订阅";
    const card = page.locator(".proxy-card").filter({ hasText: name });
    async function save() {
      await layout();
      await button("保存").tap();
      await dialog.waitFor({ state: "hidden" });
      assert.doesNotMatch(await card.innerText(), /first|second|example\.org/);
    }
    await dialog.getByLabel("订阅名称").fill(name);
    await address.fill(url);
    await save();
    await card.getByRole("button", { name: "编辑" }).tap();
    assert.equal(await address.inputValue(), "");
    await address.fill(replacement);
    await save();
    await card.getByRole("button", { name: "编辑" }).tap();
    assert.equal(await address.inputValue(), "");
    await dialog.getByLabel("订阅名称").fill(name + " 2");
    await save();
    const change = { action: "subscription", name, autoUpdate: true };
    assert.deepEqual(writes, [
      { ...change, revision: "", url },
      { ...change, id: "created", revision: "1".padStart(32, "0"), url: replacement },
      { ...change, id: "created", revision: "2".padStart(32, "0"), name: name + " 2" },
    ]);
  });

  test(width + "px 代理子菜单, 订阅默认自动更新和跨订阅分组排序", async t => {
    const { page, button, dialog, writes, layout } = await open(t, width);
    if (width === 320) await button("打开主菜单").tap();
    await button("代理").tap();
    await button("订阅").tap();
    await button("添加订阅").waitFor();
    await layout();
    await button("添加订阅").tap();
    await dialog.getByLabel("订阅名称").fill("第三个订阅");
    await dialog.getByLabel("订阅地址").fill("https://example.org/path");
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(writes[0], { action: "subscription", revision: "", name: "第三个订阅", autoUpdate: true, url: "https://example.org/path" });
    if (width === 320) await button("打开主菜单").tap();
    await button("分组").tap();
    await page.getByText("分组为空, 当前使用直连.").waitFor();
    await layout();
    await button("编辑").first().tap();
    await button("上移 订阅 B · 香港 01").tap();
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(writes[1], {
      action: "group", id: "g0", revision: "3".repeat(32), name: "工作", strategy: "fallback",
      members: [{ subscription: "s1", node: "香港 01" }, { subscription: "s0", node: "香港 01" }],
    });
  });

  test(width + "px 设备仅选择分组或订阅, 版本冲突后展示最新配置重新确认", async t => {
    const { page, button, dialog, state, writes, visit, layout } = await open(t, width);
    const mac = "02:12:34:56:78:9a";
    await visit("devices");
    await page.getByRole("button", { name: /Living-Room/ }).tap();
    await button("设置代理").tap();
    await dialog.getByRole("button", { name: /代理模式/ }).tap();
    await page.getByRole("option", { name: "智能分流" }).tap();
    await dialog.getByRole("button", { name: /代理出口/ }).tap();
    await page.getByRole("option", { name: "分组 · 工作" }).waitFor();
    assert.equal(await page.locator(".zone-popover").getByRole("option").count(), 4);
    await page.getByRole("option", { name: "分组 · 工作" }).tap();
    await layout();
    state.devices = [{ mac, mode: "global", target: "g1", revision: "a".repeat(32) }];
    await button("保存").tap();
    await page.getByText(/代理配置已变化/).waitFor();
    await page.getByText(/分组为空, 当前使用直连/).waitFor();
    await button("修改代理").tap();
    await dialog.getByRole("button", { name: /代理出口/ }).tap();
    await page.getByRole("option", { name: "订阅 · 订阅 A" }).tap();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText(/当前节点 ·/).waitFor();
    assert.deepEqual(writes, [
      { action: "device", mac, revision: "", mode: "smart", target: "g0" },
      { action: "device", mac, revision: "a".repeat(32), mode: "global", target: "s0" },
    ]);
  });
}

test("内核检查失败后重新检查, 已是最新版本时保留检查入口", async t => {
  const { page, state, button, visit } = await open(t, 320);
  await page.route("**/api/session/proxy", route => {
    if (route.request().method() !== "POST") return route.fallback();
    state.task = { action: "check-update", state: "failed", reason: "检查版本失败" };
    if (state.service.latest) state.task = { action: "check-update", state: "success" };
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  await button("检查更新").tap();
  await page.getByText("检查版本失败").waitFor();
  state.service.latest = state.service.version;
  await button("重新检查").tap();
  await page.getByText("已是最新版本").waitFor();
  assert.equal(await button("更新内核").count(), 0);
  await button("检查更新").waitFor();
});

test("内核确认弹窗锁定检查结果, 目标变化时重读并重新确认", async t => {
  const { page, state, button, dialog, writes, visit } = await open(t, 1280);
  const { service } = state;
  function release(version: string, revision: string) {
    service.downloadUrl = service.downloadUrl.replaceAll(service.recommended, version);
    service.latest = service.recommended = version;
    service.packageRevision = revision;
  }
  await page.route("**/api/session/proxy", route => {
    if (route.request().method() !== "POST") return route.fallback();
    const command = route.request().postDataJSON();
    writes.push(command);
    if (command.revision !== service.packageRevision) return route.fulfill({ status: 412 });
    service.version = service.recommended;
    state.task = { action: "update", state: "success" };
    return route.fulfill({ status: 202, json: state });
  });
  release("v1.20.0", "b".repeat(32));
  await visit("proxy");
  await button("更新内核").tap();
  await dialog.getByText(/更新至 v1.20.0/).waitFor();
  release("v1.21.0", "c".repeat(32));
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await page.getByText(/可更新至 v1.21.0/).waitFor();
  await dialog.getByText(/更新至 v1.20.0/).waitFor();
  await button("确认").tap();
  await page.getByText(/代理配置已变化/).waitFor();
  await button("更新内核").tap();
  await dialog.getByText(/更新至 v1.21.0/).waitFor();
  await button("确认").tap();
  await page.getByText("更新成功").waitFor();
  assert.deepEqual(writes, ["b", "c"].map(v => ({ action: "update", revision: v.repeat(32) })));
});

test("折叠侧栏显示代理菜单, 本地上传确认, 自定义分流规则", async t => {
  const { page, button, visit, state, writes, layout } = await open(t, 1280);
  state.service.installed = state.service.running = state.service.enabled = false;
  await button("收起侧边栏").tap();
  await button("代理").tap();
  await page.getByRole("menuitem", { name: "概览" }).tap();
  await button("安装并启用").waitFor();
  assert.equal(await page.getByRole("link", { name: /下载 mihomo/ }).getAttribute("href"), state.service.downloadUrl);
  await layout();
  await page.getByLabel("Mihomo 安装包").setInputFiles({ name: "mihomo.gz", mimeType: "application/gzip", buffer: Buffer.from("archive") });
  await button("确认").waitFor();
  await page.getByText("取消", { exact: true }).tap();
  await visit("proxy-rules");
  await button("编辑规则").tap();
  await page.getByLabel("指定代理").fill("203.0.113.0/24\nexample.net\n");
  await layout();
  await button("保存").tap();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ action: "rules", revision: "5".repeat(32), direct: ["example.org"], proxy: ["203.0.113.0/24", "example.net"] }]);
});

test("服务停用时保留原有分组成员, 订阅异常时避免误清理", async t => {
  const { page, button, state, visit } = await open(t, 320);
  state.service.running = state.service.enabled = false;
  state.subscriptions.forEach(sub => sub.nodes = []);
  await visit("proxy-groups");
  await page.getByText(/启动后可核对成员状态/).first().waitFor();
  await button("编辑").first().tap();
  await page.getByText(/订阅 A · 香港 01/).waitFor();
  assert.equal(await button("清理已移除节点").count(), 0);
  await page.getByText("取消", { exact: true }).tap();
  await visit("proxy");
  await page.getByText("已停用").waitFor();
  state.service.running = state.service.enabled = true;
  state.subscriptions.forEach(sub => sub.error = "首次更新失败");
  await visit("proxy-groups");
  await page.getByText(/2 个节点暂时无法核对/).waitFor();
  await button("编辑").first().tap();
  await page.getByText(/订阅 A · 香港 01/).waitFor();
  assert.equal(await button("清理已移除节点").count(), 0);
});

test("手动上传失败后保留入口, 重新上传并轮询任务, 自动刷新服务状态", async t => {
  const { page, button, state, visit, layout } = await open(t, 320);
  state.service.installed = state.service.running = state.service.enabled = false;
  state.service.size = 7;
  state.service.packageRevision = "b".repeat(32);
  let uploads = 0;
  await page.route("**/api/session/proxy/upload?revision=*", route => {
    uploads++;
    const req = route.request();
    assert.equal(req.method(), "POST");
    assert.equal(req.headers()["content-type"], "application/octet-stream");
    assert.equal(req.headers()["x-capybara-request"], "1");
    assert.equal(req.postDataBuffer()?.toString(), "archive");
    assert.equal(new URL(req.url()).searchParams.get("revision"), state.service.packageRevision);
    state.task = { state: "running", action: "upload", progress: "正在检查安装包" };
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  await button("安装并启用").waitFor();
  await layout();
  async function upload() {
    await page.getByLabel("Mihomo 安装包").setInputFiles({ name: "mihomo.gz", mimeType: "application/gzip", buffer: Buffer.from("archive") });
    await button("确认").tap();
    await page.getByText("正在检查安装包").waitFor();
    assert.ok(await button("手动上传").isDisabled());
  }
  await upload();
  state.task = { state: "failed", action: "upload", reason: "测试安装失败" };
  await page.getByText("测试安装失败").waitFor();
  await upload();
  state.task = { state: "success", action: "upload" };
  state.service.installed = state.service.running = state.service.enabled = true;
  await page.getByText("运行中").waitFor();
  assert.equal(uploads, 2);
  assert.equal(await page.getByText("测试安装失败").count(), 0);
});

test("安装失败可从概览重试, 服务成功后提供停用确认", async t => {
  const { page, button, state, visit } = await open(t, 1280);
  state.service.installed = state.service.running = state.service.enabled = false;
  let attempts = 0;
  await page.route("**/api/session/proxy", route => {
    const request = route.request();
    if (request.method() !== "POST") return route.fallback();
    assert.deepEqual(request.postDataJSON(), { action: "install", revision: state.service.revision });
    if (!attempts++) {
      state.task = { state: "failed", action: "install", reason: "测试下载失败" };
    } else {
      state.service.installed = state.service.running = state.service.enabled = true;
      state.task = { state: "success", action: "install" };
    }
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  await button("安装并启用").waitFor();
  assert.equal(attempts, 0);
  await button("安装并启用").tap();
  await page.getByText("测试下载失败").waitFor();
  await button("重试安装").tap();
  await page.getByText("运行中").waitFor();
  await page.getByText("启用代理", { exact: true }).tap();
  await page.getByText(/停用后, 已设置代理的设备将使用直连/).waitFor();
  await page.getByText("取消", { exact: true }).tap();
  assert.equal(attempts, 2);
});
