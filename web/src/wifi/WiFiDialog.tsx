import { Button, Form, Modal, Spinner } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { message, SessionError } from "../api/session";
import { type WiFiAPI, type WiFiConfig, type WiFiInput } from "../api/wifi";
import { connectionRisk, dialogAction, validateDraft, type WiFiAction } from "./actions";
import { ConnectionWarning } from "./ConnectionWarning";
import { WiFiConfirmation } from "./WiFiConfirmation";
import { bandIDs, initialInput, isDualBandRadio } from "./bands";
import { BandPicker } from "./BandPicker";
import { WiFiCredentials } from "./WiFiCredentials";
import { WiFiFields } from "./WiFiFields";
import { bandName } from "./labels";

interface Props {
  api: WiFiAPI;
  action: WiFiAction;
  config: WiFiConfig;
  onClose: () => void;
  onSave: (config: WiFiConfig | null) => void;
}

export function WiFiDialog({ api, action, config, onClose, onSave }: Props) {
  const network = action.kind === "add" ? undefined : action.network;
  const [draft, setDraft] = useState(() => {
    const value = initialInput(config.radios);
    return network ? { ...value, ssid: network.ssid, radio: network.radio, secondary: network.secondary } : value;
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState(false);
  const destructive = action.kind === "delete" || (action.kind === "power" && !action.enabled);
  const { invalid, unchanged } = validateDraft(action, draft, config);
  const showError = action.kind !== "add" || draft.password || !bandIDs(draft).length;
  function change(patch: Partial<WiFiInput>) {
    setDraft({ ...draft, ...patch });
    setError("");
  }
  const operation = dialogAction(action, api, draft);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || invalid || unchanged || conflict) return;
    setBusy(true);
    setError("");
    try {
      const result = await operation.submit();
      onSave(result);
      onClose();
    } catch (cause) {
      // 关闭弹窗后列表会重新读取当前配置. 保留冲突状态直到用户重新选择权限.
      setConflict(cause instanceof SessionError && cause.status === 409
        && ["internet", "lan", "admin", "isolate"].includes(action.kind));
      setError(message(cause));
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog className="wifi-dialog">
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{operation.title}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-4">
              {network && action.kind !== "edit" && (
                <div className="wrap-anywhere">
                  <strong className="wifi-name"><bdi>{network.ssid}</bdi></strong>
                  {action.kind !== "bands" && <p className="text-sm text-muted">{bandName(network, config.radios)}</p>}
                </div>
              )}
              {!network ? (
                <WiFiFields radios={config.radios} draft={draft} busy={busy} change={change} />
              ) : action.kind === "edit" ? (
                <WiFiCredentials draft={draft} network={network} busy={busy} change={change}
                  sixGHz={config.radios.some(r => r.id === network.radio && r.band === "6g")} />
              ) : action.kind === "bands" ? (
                <>
                  <BandPicker radios={config.radios.filter(isDualBandRadio)} value={draft} busy={busy} enabled={!network.disabled}
                    onChange={change} />
                  <p className="text-sm text-muted">沿用当前 WiFi 名称和密码.{network.disabled && " 保存后保持停用."}</p>
                </>
              ) : <WiFiConfirmation action={action} />}
              {showError && invalid && <p className="text-sm text-danger">{invalid}</p>}
              {error && <p className="text-sm text-danger">{error}{conflict && ". 请关闭弹窗并根据最新配置重新确认."}</p>}
            </Modal.Body>
            <Modal.Footer>
              <ConnectionWarning risk={connectionRisk(action)} />
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              <Button type="submit" variant={destructive ? "danger" : "primary"} isDisabled={!!invalid || unchanged || conflict} isPending={busy}>
                {busy && <Spinner size="sm" color="current" />}
                {operation.button}
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
