import { Button, Form, Modal, Spinner } from "@heroui/react";
import { useState } from "react";
import { message, SessionError } from "../api/session";
import type { WiFiAPI, WiFiConfig } from "../api/wifi";
import { addInput, connectionRisk, editChanges, editDraft, type WiFiAction, type WiFiDraft } from "./actions";
import { bandIDs, initialInput } from "./bands";
import { ConnectionWarning } from "./ConnectionWarning";
import { WiFiConfirmation } from "./WiFiConfirmation";
import { WiFiFields } from "./WiFiFields";

interface Props {
  api: WiFiAPI;
  action: WiFiAction;
  config: WiFiConfig;
  onClose: (stale: boolean) => void;
  onSave: (config: WiFiConfig | null) => void;
}

export function WiFiDialog({ api, action, config, onClose, onSave }: Props) {
  const network = action.kind === "edit" ? action.network : undefined;
  const [draft, setDraft] = useState<WiFiDraft>(() => network ? editDraft(network, config) : initialInput(config.radios));
  const [deleting, setDeleting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [reloadReason, setReloadReason] = useState<"recovery" | "conflict">();
  const stale = !!reloadReason;
  const locked = busy || stale;
  const input = network ? undefined : addInput(draft, config);
  const changes = network ? editChanges(network, draft, config) : {};
  const update = typeof changes === "string" ? {} : changes;
  const invalid = typeof input === "string" ? input : typeof changes === "string" ? changes : "";
  const unchanged = !!network && !Object.keys(update).length;
  const showError = !!network || !!draft.password || draft.encryption === "none" || !bandIDs(draft).length
    || !!draft.upload || !!draft.download;
  const risk = network ? connectionRisk(network, deleting ? "delete" : update) : null;

  function change(patch: Partial<WiFiDraft>) {
    setDraft({ ...draft, ...patch });
    setError("");
  }

  function confirmDelete(open: boolean) {
    setDeleting(open);
    setError("");
  }

  async function save() {
    if (locked || (!deleting && (invalid || unchanged))) return;
    setBusy(true);
    setError("");
    try {
      // 以打开弹窗时的网络标识提交. 删除始终针对原网络, 编辑只发送一次变更.
      if (network) onSave(deleting ? await api.deleteWiFi(network) : await api.updateWiFi(network, update));
      else if (input && typeof input !== "string") onSave(await api.addWiFi(input));
      onClose(false);
    } catch (cause) {
      // 恢复会改变关联热点和网卡, 新增弹窗也要重载. 普通新增冲突允许直接调整草稿.
      const recovery = cause instanceof SessionError && (cause.status === 424 || cause.action === "wifiRecovered");
      const conflict = !!network && !recovery && cause instanceof SessionError && cause.status === 409;
      setReloadReason(recovery ? "recovery" : conflict ? "conflict" : undefined);
      const hint = deleting ? ". 请关闭弹窗并重新确认名称和频段." : ". 请关闭弹窗, 核对最新频段和设置后重新确认.";
      setError(message(cause) + (conflict ? hint : ""));
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(stale); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog className="wifi-dialog">
          <Form key={deleting ? "delete" : "fields"} onSubmit={event => {
            event.preventDefault();
            if (!deleting) void save();
          }}>
            <Modal.Header>
              <Modal.Heading>{deleting ? "删除 WiFi" : network ? "编辑 WiFi" : "添加 WiFi"}</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="flex flex-col gap-4">
              {deleting && network ? <WiFiConfirmation network={network} radios={config.radios} /> : (
                <>
                  <WiFiFields radios={config.radios} draft={draft} network={network} busy={locked} change={change} />
                  {network && (
                    <div className="flex items-center justify-between gap-2 border-t border-separator pt-4">
                      <span className="text-sm font-medium">危险操作</span>
                      <Button type="button" variant="danger-soft" isDisabled={locked} onPress={() => confirmDelete(true)}>
                        删除 WiFi
                      </Button>
                    </div>
                  )}
                </>
              )}
            </Modal.Body>
            <Modal.Footer>
              {!stale && <ConnectionWarning risk={risk} />}
              {!deleting && showError && invalid && <p className="w-full text-sm text-danger">{invalid}</p>}
              {error && <p role="alert" className="w-full text-sm text-danger">{error}</p>}
              <Button type="button" variant="secondary" isDisabled={busy}
                onPress={() => deleting && !stale ? confirmDelete(false) : onClose(stale)}>
                {reloadReason === "recovery" ? "重新加载" : "取消"}
              </Button>
              {deleting ? (
                <Button type="button" variant="danger" isDisabled={stale} isPending={busy} onPress={save}>
                  {busy && <Spinner size="sm" color="current" />}确认删除
                </Button>
              ) : (
                <Button type="submit" isDisabled={!!invalid || unchanged || stale} isPending={busy}>
                  {busy && <Spinner size="sm" color="current" />}{network || draft.enabled === false ? "保存" : "保存并应用"}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
