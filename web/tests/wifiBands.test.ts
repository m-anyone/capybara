import { test } from "node:test";
import assert from "node:assert/strict";
import { editChanges, editDraft } from "../src/wifi/actions.ts";
import { permissions } from "../src/wifi/access.ts";
import { initialInput, toggleBand, bandIDs } from "../src/wifi/bands.ts";
import { bandName, radioName } from "../src/wifi/labels.ts";
import { simulateWiFi } from "../dev/wifiSimulation.ts";

const radios = ["2g", "5g", "5g", "6g"].map((band, i) => ({ band, id: "r" + i, disabled: i === 1 }));

test("频段选择优先已启用设备, 同频替换, 双频可切单频", () => {
  const initial = initialInput(radios);
  assert.deepEqual(bandIDs(initial), ["r0", "r2"]);
  assert.equal(initial.lan, false);
  assert.equal(initial.admin, false);
  assert.equal(initial.internet, true);
  const swapped = toggleBand(radios, initial, radios[1]);
  assert.deepEqual(bandIDs(swapped), ["r0", "r1"]);
  const high = toggleBand(radios, swapped, radios[0]);
  assert.deepEqual(bandIDs(high), ["r1"]);
  assert.deepEqual(bandIDs(toggleBand(radios, high, radios[1])), []);
  assert.deepEqual(bandIDs(toggleBand(radios, initial, radios[3])), ["r3"]);
  assert.equal(initialInput([radios[3]]).encryption, "sae");
  assert.equal(radioName(radios[1], radios), "5 GHz · r1");
  assert.equal(radioName(radios[0], radios), "2.4 GHz");
});

test("双频展示与单次开关仅修改目标权限, 迁移时关闭管理页和有线 LAN", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const network = config.networks[0];
  assert.equal(bandName(network, config.radios), "2.4 GHz + 5 GHz");
  const draft = editDraft(network, config);
  assert.deepEqual(editChanges(network, draft, config), {});
  for (const { key } of permissions) {
    const access = { internet: true, lan: true, admin: true, [key]: false };
    assert.deepEqual(editChanges(network, { ...draft, [key]: false }, config), { access });
  }
  const shared = { ...network, gateway: undefined };
  const isolated = { ...editDraft(shared, config), isolate: true };
  assert.deepEqual(editChanges(shared, isolated, config), {
    access: { internet: true, lan: false, admin: false },
  });
  assert.deepEqual(editChanges(shared, { ...isolated, isolate: false }, config), {});
});

test("同一草稿合并频段, 加密, 名称和启停变更, 保留原凭据", async () => {
  const config = (await simulateWiFi().loadWiFi())!;
  const network = config.networks[0];
  const draft = editDraft(network, config);
  assert.equal(draft.password, "");
  assert.equal(draft.encryption, "sae-mixed");
  assert.deepEqual(editChanges(network, { ...draft, enabled: false, secondary: undefined, ssid: "New", encryption: "sae" }, config), {
    enabled: false, radios: ["radio0"], newSSID: "New", encryption: "sae",
  });
  const open = { ...network, encryption: "none", secondary: undefined, canChangeBands: false };
  const current = editDraft(open, config);
  assert.deepEqual(editChanges(open, current, config), {});
  assert.deepEqual(editChanges(open, { ...current, password: "12345678" }, config), {
    password: "12345678", encryption: "psk2",
  });
  const managed = { ...open, encryption: "wpa2", canToggle: false };
  assert.deepEqual(editChanges(managed, { ...editDraft(managed, config), ssid: "A" }, config), { newSSID: "A" });
});
