import { test } from "node:test";
import assert from "node:assert/strict";
import { simulateWiFi } from "../dev/wifiSimulation.ts";
import { SessionError } from "../src/api/session.ts";

const input = {
  ssid: "测试", password: "abc12345", radio: "radio0", secondary: "radio1", encryption: "sae" as const, internet: false,
};

const version = (n: number) => n.toString(16).padStart(32, "0");

test("同名热点改密后, 旧页面的凭据, 启停, 权限及删除操作均需重读", async () => {
  const api = simulateWiFi();
  const [home, other] = (await api.loadWiFi())!.networks;
  const newer = (await api.updateWiFi(home, { password: input.password }))!;
  assert.notEqual(newer.networks[0].revision, home.revision);
  assert.equal(newer.networks[1].revision, other.revision);
  assert.ok(!JSON.stringify(newer).includes(input.password));
  await assert.rejects(api.editWiFi(home, home.ssid, "another-secret"), { status: 409 });
  await assert.rejects(api.updateWiFi(home, { encryption: "sae" }), { status: 409 });
  await assert.rejects(api.setWiFiEnabled(home, false), { status: 409 });
  await assert.rejects(api.setWiFiAccess(home, false, false, false), { status: 409 });
  await assert.rejects(api.deleteWiFi(home), { status: 409 });
  assert.deepEqual(await api.loadWiFi(), newer);
});

test("模拟 MT6000 双频设备, 每个 WiFi 都有独立网段和连接设备数", async () => {
  const config = await simulateWiFi().loadWiFi();
  assert.deepEqual(config?.radios.map(row => [row.id, row.band]), [["radio0", "2g"], ["radio1", "5g"]]);
  assert.deepEqual(config?.networks.map(row => [
    row.ssid, row.radio, row.secondary, row.internet, row.lan, row.admin, row.connected, row.gateway,
  ]), [
    ["客厅", "radio0", "radio1", true, true, true, 5, "192.168.240.1"],
    ["智能家居", "radio0", undefined, false, false, false, 2, "192.168.241.1"],
  ]);
  assert.ok(config?.networks.every(row => row.canChangeBands && row.canToggle && !row.disabled));
  assert.deepEqual(config.networks.map(row => row.runtime), [
    [{ radio: "radio0", state: "running" }, { radio: "radio1", state: "running" }],
    [{ radio: "radio0", state: "running" }],
  ]);
  const empty = simulateWiFi(false);
  assert.deepEqual(await empty.loadWiFi(), { radios: [], networks: [] });
  await assert.rejects(empty.addWiFi(input));
});

test("新增双频 WiFi 从零台连接开始, 仅保存公开字段, 删除与重置互相独立", async () => {
  const api = simulateWiFi();
  const saved = await api.addWiFi(input);
  assert.equal(saved?.networks.length, 3);
  assert.ok(!JSON.stringify(saved).includes(input.password));
  const ref = saved!.networks.at(-1)!;
  assert.equal(ref.gateway, "192.168.242.1");
  assert.equal(ref.connected, 0);
  assert.equal(ref.disabled, false);
  assert.equal(ref.lan, false);
  assert.equal(ref.admin, false);
  assert.equal(ref.secondary, "radio1");
  assert.equal(ref.canChangeBands, true);
  await assert.rejects(api.addWiFi(input));
  assert.equal((await simulateWiFi().loadWiFi())?.networks.length, 2);
  assert.equal((await api.deleteWiFi(ref))?.networks.length, 2);
  await assert.rejects(api.deleteWiFi(ref));
});

test("双频 WiFi 共用限速, 调整权限和频段后保留, 同时编辑按热点版本确认", async () => {
  const api = simulateWiFi();
  const access = { internet: true, lan: false, admin: false };
  const limit = { upload: 1000, download: 12000 };
  const original = (await api.addWiFi({ ...input, ...access, limit }))!.networks.at(-1)!;
  assert.deepEqual(original.limit, limit);
  const single = (await api.setWiFiBands(original, ["radio1"]))!.networks.at(-1)!;
  const current = (await api.setWiFiAccess(single, true, true, false))!.networks.at(-1)!;
  assert.deepEqual(current.limit, limit);
  const oneWay = { ...limit, upload: 0 };
  const edit = { access: { ...access, lan: true, limit: oneWay } };
  const cancel = { access: { ...edit.access, limit: { upload: 0, download: 0 } } };
  const updated = (await api.updateWiFi(current, edit))!;
  const latest = updated.networks.at(-1)!;
  assert.deepEqual(latest.limit, oneWay);
  assert.notEqual(current.revision, latest.revision);
  await assert.rejects(api.updateWiFi(current, cancel), { status: 409 });
  assert.deepEqual(await api.loadWiFi(), updated);
  await api.updateWiFi(updated.networks[0], edit);
  const cleared = (await api.updateWiFi(latest, cancel))!.networks;
  assert.equal(cleared.at(-1)!.limit, undefined);
  assert.deepEqual(cleared[0].limit, oneWay);
});

test("删除需重新确认增减的频段, 运行状态和连接数变化允许继续删除", async () => {
  const api = simulateWiFi();
  const [home, iot] = (await api.loadWiFi())!.networks;
  const expanded = (await api.setWiFiBands(iot, ["radio0", "radio1"]))!;
  await assert.rejects(api.deleteWiFi(iot), { status: 409 });
  assert.deepEqual(await api.loadWiFi(), expanded);
  const reduced = (await api.setWiFiBands(home, ["radio0"]))!;
  await assert.rejects(api.deleteWiFi(home), { status: 409 });
  assert.deepEqual(await api.loadWiFi(), reduced);
  api.set5GHzState("failed");
  const confirmed = { ...expanded.networks[1], connected: 8 };
  assert.deepEqual((await api.deleteWiFi(confirmed))?.networks.map(n => n.id), [home.id]);
});

test("原主网卡和名称相同时, 增减或替换副网卡会阻止旧窗口的全部编辑操作", async () => {
  const api = simulateWiFi();
  const [home, iot] = (await api.loadWiFi())!.networks;
  await api.setWiFiBands(home, ["radio0"]);
  const changed = (await api.setWiFiBands(iot, ["radio0", "radio1"]))!;
  const replaced = { ...changed.networks[1], secondary: "radio2" };
  const conflict = { status: 409, message: /配置冲突.*修改已取消/ };
  for (const stale of [home, iot, replaced]) {
    await assert.rejects(api.editWiFi(stale, input.ssid, input.password), conflict);
    await assert.rejects(api.updateWiFi(stale, { enabled: false }), conflict);
    await assert.rejects(api.setWiFiEnabled(stale, false), conflict);
    await assert.rejects(api.setWiFiAccess(stale, !stale.internet, false, false), conflict);
    await assert.rejects(api.setWiFiBands(stale, ["radio1"]), conflict);
    assert.deepEqual(await api.loadWiFi(), changed);
  }
  // 刷新后再次确认, 即使 5 GHz 的运行状态和连接数发生变化也能停用整组.
  api.set5GHzState("failed");
  const current = changed.networks[1];
  const saved = await api.updateWiFi(current, { enabled: false });
  assert.equal(saved?.networks[1].disabled, true);
  assert.deepEqual(saved?.networks[1].runtime?.map(band => band.state), ["disabled", "disabled"]);
});

test("双频编辑保持网段和权限, 变更后重置连接数, 拒绝过期标识与冲突", async () => {
  const api = simulateWiFi();
  const before = (await api.loadWiFi())!;
  const [home, iot] = before.networks;
  assert.deepEqual(await api.editWiFi(home, home.ssid, ""), before);
  await assert.rejects(api.editWiFi(home, iot.ssid, input.password), SessionError);
  await assert.rejects(api.editWiFi(home, input.ssid, "short"), SessionError);
  assert.deepEqual(await api.loadWiFi(), before);
  const renamed = { ...home, revision: version(1), ssid: input.ssid, connected: 0 };
  const result = await api.editWiFi(home, input.ssid);
  assert.deepEqual(result?.networks, [renamed, iot]);
  assert.deepEqual(result?.radios.map(r => r.settings?.ssids), [[input.ssid, iot.ssid], [input.ssid]]);
  await assert.rejects(api.editWiFi(home, input.ssid, input.password), { status: 409 });
  assert.deepEqual((await api.editWiFi(iot, iot.ssid, input.password))?.networks, [renamed, { ...iot, revision: version(1), connected: 0 }]);
  const disabled = (await api.setWiFiEnabled(renamed, false))!.networks[0];
  const edited = await api.editWiFi(disabled, home.ssid, input.password);
  assert.deepEqual(edited?.networks[0], { ...disabled, revision: version(3), ssid: home.ssid });
  assert.deepEqual(await api.loadWiFi(), edited);
});

test("开放网络设置密码后按频段启用 WPA2 或 WPA3, 其他认证保留原认证设置", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const custom = config.networks[1];
  for (const band of ["2g", "5g", "6g"]) {
    const item = { ...custom, encryption: "none" };
    const api = simulateWiFi({ radios: [{ ...config.radios[0], band }], networks: [item] });
    const open = (await api.editWiFi(item, input.ssid))!.networks[0];
    assert.equal(open.encryption, "none");
    const secured = (await api.editWiFi(open, open.ssid, input.password))!.networks[0];
    assert.deepEqual(secured, { ...open, revision: version(2), encryption: band === "6g" ? "sae" : "psk2" });
  }
  custom.encryption = "wpa2";
  custom.canToggle = false;
  const api = simulateWiFi(config);
  await assert.rejects(api.editWiFi(custom, input.ssid, input.password), SessionError);
  assert.deepEqual(await api.loadWiFi(), config);
  assert.deepEqual((await api.editWiFi(custom, input.ssid))?.networks[1], { ...custom, revision: version(1), ssid: input.ssid, connected: 0 });
});

test("单频与双频互换, 切换公网权限时保留网关和连接数, 拒绝过期标识", async () => {
  const api = simulateWiFi();
  const home = (await api.loadWiFi())!.networks[0];
  const single = (await api.setWiFiBands(home, ["radio1"]))!.networks[0];
  assert.equal(single.radio, "radio1");
  assert.equal(single.secondary, undefined);
  assert.equal(single.gateway, home.gateway);
  assert.equal(single.connected, 5);
  await assert.rejects(api.setWiFiAccess(home, false, true, true), { status: 409 });
  const local = (await api.setWiFiAccess(single, false, true, true))!.networks[0];
  assert.deepEqual(local, { ...single, revision: version(2), internet: false, lan: true, admin: true });
  const paired = (await api.setWiFiBands(local, ["radio0", "radio1"]))!.networks[0];
  assert.deepEqual(paired, { ...home, revision: version(3), internet: false });
  assert.equal(home.internet, true);
});

test("独立设置公网, 有线 LAN 互访和管理页访问权限, 变更仅影响目标 WiFi", async () => {
  const api = simulateWiFi();
  const before = await api.loadWiFi();
  const saved = await api.addWiFi({ ...input, lan: true, internet: false, admin: true });
  let current = saved!.networks.at(-1)!;
  assert.equal(current.lan, true);
  assert.equal(current.internet, false);
  assert.equal(current.admin, true);
  for (const internet of [true, false]) {
    for (const lan of [false, true]) {
      for (const admin of [false, true]) {
        const result = await api.setWiFiAccess(current, internet, lan, admin);
        const revision = result!.networks.at(-1)!.revision;
        assert.notEqual(revision, current.revision);
        assert.deepEqual(result?.networks, [...before!.networks, { ...current, revision, internet, lan, admin }]);
        current = result!.networks.at(-1)!;
      }
    }
  }
});

test("旧共享网络在保存权限时迁移至独立网段, 自定义网络维持原状", async () => {
  const initial = (await simulateWiFi().loadWiFi())!;
  const [shared, custom] = initial.networks;
  delete shared.gateway;
  delete shared.lan;
  delete shared.admin;
  delete custom.gateway;
  custom.canToggle = false;
  const api = simulateWiFi(initial);
  const migrated = (await api.setWiFiAccess(shared, shared.internet, false, false))!.networks[0];
  assert.deepEqual(migrated, { ...shared, revision: version(1), lan: false, admin: false, gateway: "192.168.240.1" });
  const next = (await api.setWiFiAccess(migrated, true, false, true))!.networks[0];
  assert.deepEqual(next, { ...migrated, revision: version(2), admin: true });
  await assert.rejects(api.setWiFiAccess(shared, shared.internet, false, false), { status: 409 });
  await assert.rejects(api.setWiFiAccess(custom, true, true, true), SessionError);
  await assert.rejects(api.setWiFiBands(custom, ["radio1"]), SessionError);
  await assert.rejects(api.deleteWiFi(custom), SessionError);
  assert.deepEqual((await api.loadWiFi())?.networks, [next, custom]);
});

test("频段编辑校验设备和同名冲突, 失败后保留原配置", async () => {
  const api = simulateWiFi();
  const before = await api.addWiFi({ ...input, ssid: "智能家居", radio: "radio1", secondary: undefined });
  const other = before!.networks.at(-1)!;
  for (const ids of [[], ["radio2"], ["radio1", "radio1"], ["radio1", "radio0"]]) {
    await assert.rejects(api.setWiFiBands(other, ids));
  }
  assert.deepEqual(await api.loadWiFi(), before);
});

test("独立网段分配至 254 后拒绝超额新增, 删除网络后复用释放的网段", async () => {
  const api = simulateWiFi();
  for (let i = 0; i < 13; i++) await api.addWiFi({ ...input, ssid: "访客" + i });
  const full = (await api.loadWiFi())!.networks;
  assert.equal(new Set(full.map(row => row.gateway)).size, 15);
  assert.equal(full.at(-1)?.gateway, "192.168.254.1");
  await assert.rejects(api.addWiFi(input), err => err instanceof SessionError && err.status === 409);
  await api.deleteWiFi(full[4]);
  const added = (await api.addWiFi(input))!.networks.at(-1)!;
  assert.equal(added.gateway, full[4].gateway);
  assert.notEqual(added.id, full[4].id);
});

test("旧共享网络迁移时校验权限和空闲网段, 分配失败时保留原配置", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const [shared, existing] = config.networks;
  delete shared.gateway;
  shared.canChangeBands = false;
  existing.gateway = "192.168.240.254";
  const api = simulateWiFi(config);
  await assert.rejects(api.setWiFiBands(shared, ["radio1"]), { status: 409 });
  const invalid = 0 as unknown as boolean;
  await assert.rejects(api.setWiFiAccess(shared, false, invalid, false), { status: 400 });
  await assert.rejects(api.setWiFiAccess(shared, false, false, invalid), { status: 400 });
  assert.deepEqual(await api.loadWiFi(), config);
  for (let i = 0; i < 14; i++) await api.addWiFi({ ...input, ssid: "测试" + i });
  const before = await api.loadWiFi();
  await assert.rejects(api.setWiFiAccess(shared, false, false, false), { status: 409, message: /修改已取消/ });
  assert.deepEqual(await api.loadWiFi(), before);
});

test("双频整体停用保留网关和权限, 重新启用从零台开始, 其他热点照常运行", async () => {
  const api = simulateWiFi();
  const before = (await api.loadWiFi())!;
  const [home, iot] = before.networks;
  assert.deepEqual(await api.setWiFiEnabled(home, true), before);
  const off = {
    ...home, revision: version(1), disabled: true, connected: 0,
    runtime: [{ radio: "radio0", state: "disabled" }, { radio: "radio1", state: "disabled" }],
  };
  const disabled = await api.setWiFiEnabled(home, false);
  assert.deepEqual(disabled?.networks, [off, iot]);
  assert.deepEqual(disabled?.radios[0], before.radios[0]);
  assert.equal(disabled?.radios[1].settings?.currentChannel, undefined);
  await assert.rejects(api.setWiFiEnabled(home, false), { status: 409 });
  assert.deepEqual(await api.setWiFiEnabled(off, false), disabled);
  assert.deepEqual(await api.loadWiFi(), disabled);
  assert.deepEqual(await api.setWiFiEnabled(off, true), { ...before, networks: [{ ...home, revision: version(2), connected: 0 }, iot] });
  assert.equal(home.connected, 5);
});

test("以停用状态创建, 调整频段和访问权限后仍停用, 仅在开启后启用所选无线设备", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  config.networks = [];
  for (const radio of config.radios) radio.disabled = true;
  const api = simulateWiFi(config);
  const added = (await api.addWiFi({ ...input, enabled: false }))!.networks[0];
  assert.equal(added.disabled, true);
  assert.equal(added.connected, 0);
  assert.equal(added.secondary, "radio1");
  const single = (await api.setWiFiBands(added, ["radio1"]))!.networks[0];
  assert.equal(single.disabled, true);
  const before = await api.loadWiFi();
  const changed = (await api.setWiFiAccess(single, true, true, true))!;
  assert.deepEqual(changed.radios, before?.radios);
  assert.ok(changed.radios.every(r => r.disabled));
  assert.deepEqual(changed.radios.map(r => r.settings?.ssids), [[], [single.ssid]]);
  assert.deepEqual(changed.networks, [{ ...single, revision: version(2), internet: true, lan: true, admin: true }]);
  const on = (await api.setWiFiEnabled(changed.networks[0], true))!;
  assert.deepEqual(on.networks, [{ ...changed.networks[0], revision: version(3), disabled: false, runtime: [{ radio: "radio1", state: "running" }] }]);
  assert.deepEqual(on.radios.map(r => r.disabled), [true, false]);
});

test("自定义热点可切换启用状态, 核对标识及布尔值", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const custom = config.networks[1];
  custom.canToggle = false;
  custom.canChangeBands = false;
  delete custom.gateway;
  const api = simulateWiFi(config);
  await assert.rejects(api.setWiFiEnabled({ ...custom, ssid: "旧名称" }, false), { status: 409 });
  await assert.rejects(api.setWiFiEnabled(custom, null as unknown as boolean), { status: 400 });
  assert.deepEqual(await api.loadWiFi(), config);
  const off = (await api.setWiFiEnabled(custom, false))!.networks[1];
  assert.deepEqual(off, { ...custom, revision: version(1), disabled: true, connected: 0, runtime: [{ radio: "radio0", state: "disabled" }] });
  assert.deepEqual((await api.setWiFiEnabled(off, true))?.networks[1], { ...custom, revision: version(2), connected: 0 });
});

test("5 GHz 状态独立变化, 2.4 GHz 保持正常, 恢复后仍保留用户编辑", async () => {
  const api = simulateWiFi();
  const first = (await api.loadWiFi())!;
  const before = (await api.setWiFiAccess(first.networks[0], false, true, true))!;
  for (const scenario of [
    { state: "starting" }, { state: "dfs" }, { state: "failed", reason: "setup_failed" },
    { state: "unknown", reason: "unavailable" },
  ] as const) {
    api.set5GHzState(scenario.state);
    const current = (await api.loadWiFi())!;
    assert.deepEqual(current.networks[0], {
      ...before.networks[0], connected: null,
      runtime: [{ radio: "radio0", state: "running" }, { radio: "radio1", ...scenario }],
    });
    assert.deepEqual(current.networks[1], before.networks[1]);
    assert.deepEqual(current.radios[0], before.radios[0]);
    assert.equal(current.radios[1].settings?.currentChannel, undefined);
    assert.equal(current.radios[1].settings?.revision, before.radios[1].settings?.revision);
  }
  api.set5GHzState("running");
  assert.deepEqual(await api.loadWiFi(), before);
});

test("5 GHz 异常期间新增和切换频段按网卡独立采样, 停用优先", async () => {
  const api = simulateWiFi();
  api.set5GHzState("failed");
  const failed = { radio: "radio1", state: "failed", reason: "setup_failed" };
  const running = { radio: "radio0", state: "running" };
  const added = (await api.addWiFi({ ...input, radio: "radio1", secondary: "radio0" }))!.networks.at(-1)!;
  assert.deepEqual(added.runtime, [failed, running]);
  const high = (await api.setWiFiBands(added, ["radio1"]))!.networks.at(-1)!;
  assert.deepEqual(high.runtime, [failed]);
  const off = (await api.setWiFiEnabled(high, false))!.networks.at(-1)!;
  assert.deepEqual(off.runtime, [{ radio: "radio1", state: "disabled" }]);
  assert.equal(off.connected, 0);
  const on = (await api.setWiFiEnabled(off, true))!.networks.at(-1)!;
  assert.deepEqual(on.runtime, [failed]);
  const low = (await api.setWiFiBands(on, ["radio0"]))!.networks.at(-1)!;
  assert.deepEqual(low.runtime, [running]);
  assert.equal(low.connected, 0);
});

test("双频中任一无线设备会连带开启其他热点时拒绝整组启用", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  for (const radio of config.radios) radio.disabled = true;
  const [home, iot] = config.networks;
  home.disabled = true;
  home.connected = 0;
  iot.radio = "radio1";
  const api = simulateWiFi(config);
  const before = await api.loadWiFi();
  await assert.rejects(api.setWiFiEnabled(home, true), { status: 409, message: /修改已取消/ });
  await assert.rejects(api.addWiFi(input), { status: 409, message: /请检查同名网络/ });
  assert.deepEqual(await api.loadWiFi(), before);
});

test("一次编辑按最终频段和名称查重, 同时应用认证, 访问权限和启用状态", async () => {
  const api = simulateWiFi();
  const [home, iot] = (await api.loadWiFi())!.networks;
  const access = { internet: false, lan: true, admin: false };
  const changed = (await api.updateWiFi(home, {
    newSSID: iot.ssid, radios: ["radio1"], enabled: false, encryption: "sae", password: input.password, access,
  }))!;
  const [updated, other] = changed.networks;
  assert.equal(updated.secondary, undefined);
  assert.equal(updated.ssid, iot.ssid);
  assert.equal(updated.radio, "radio1");
  assert.equal(updated.encryption, "sae");
  assert.equal(updated.gateway, home.gateway);
  assert.deepEqual([updated.internet, updated.lan, updated.admin], [false, true, false]);
  assert.equal(updated.disabled, true);
  assert.equal(updated.connected, 0);
  assert.deepEqual(updated.runtime, [{ radio: "radio1", state: "disabled" }]);
  assert.deepEqual(other, iot);
  assert.ok(!JSON.stringify(changed).includes(input.password));
  await assert.rejects(api.updateWiFi(home, { enabled: false }), { status: 409 });
  await assert.rejects(api.updateWiFi(updated, { radios: ["radio0"], enabled: true }), { status: 400 });
  assert.deepEqual(await api.loadWiFi(), changed);
});

test("开放网络只设密码时按频段补默认认证, 旧共享网络保留权限迁移网段", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const network = { ...config.networks[1], encryption: "none", gateway: undefined };
  for (const band of ["2g", "6g"]) {
    const api = simulateWiFi({ radios: [{ ...config.radios[0], band }], networks: [network] });
    const migrated = (await api.updateWiFi(network, {
      password: "", access: { internet: false, lan: false, admin: false },
    }))!.networks[0];
    assert.equal(migrated.gateway, "192.168.240.1");
    assert.equal(migrated.encryption, "none");
    const secured = await api.updateWiFi(migrated, { password: input.password });
    assert.equal(secured?.networks[0].encryption, band === "6g" ? "sae" : "psk2");
  }
});

test("启用频段冲突时保留整份配置", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  config.radios[0].disabled = true;
  config.networks[0].disabled = true;
  const api = simulateWiFi(config);
  const before = (await api.loadWiFi())!;
  await assert.rejects(api.updateWiFi(before.networks[0], {
    enabled: true, newSSID: "新网络", encryption: "sae", access: { internet: false, lan: false, admin: false },
  }), { status: 409 });
  assert.deepEqual(await api.loadWiFi(), before);
});

test("管理页关闭后, 旧的公网或有线 LAN 编辑应重新读取权限", async () => {
  for (const kind of ["internet", "lan"] as const) {
    const api = simulateWiFi();
    const network = (await api.loadWiFi())!.networks[0];
    const access = { internet: true, lan: true, admin: true, [kind]: false };
    const closed = await api.updateWiFi(network, { access: { internet: true, lan: true, admin: false } });
    assert.equal(closed!.networks[0].admin, false);
    await assert.rejects(api.updateWiFi(network, { newSSID: "新网络", enabled: false, access }), { status: 409 });
    assert.deepEqual(await api.loadWiFi(), closed);
    const confirmed = await api.updateWiFi(closed!.networks[0], { access: { ...access, admin: false } });
    assert.equal(confirmed?.networks[0].admin, false);
    assert.equal(confirmed?.networks[0][kind], false);
  }
});
