import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useCallback, useState, type FormEvent } from "react";
import { DeviceHostnameChanged, deviceHostnameError, loadDeviceHostname, saveDeviceHostname } from "../api/deviceHostname";
import type { Device } from "../api/devices";
import { message } from "../api/session";
import { useSetting } from "../hooks/useSetting";
import type { SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  onClose: () => void;
  onRefresh: () => void;
  onChange: SessionExpired;
}

export function DeviceHostnameDialog({ device, onClose, onRefresh, onChange }: Props) {
  const read = useCallback((signal: AbortSignal) => loadDeviceHostname(device.mac, signal), [device.mac]);
  const { saved, error, retry } = useSetting(read, onChange);
  const [draft, setDraft] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const [conflict, setConflict] = useState<DeviceHostnameChanged>();
  // 列表中的名称可能来自设备上报. 编辑只以弹窗读取的 DHCP 配置为准.
  const current = conflict?.current ?? saved;
  const value = draft ?? current?.hostname ?? "";
  const invalid = value === current?.hostname ? "" : deviceHostnameError(value);
  const disabled = !current || !!invalid || value === current.hostname;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    setFailure("");
    try {
      const result = await saveDeviceHostname({ ...current, hostname: value });
      if (!result) return onChange(null);
      onRefresh();
      onClose();
    } catch (cause) {
      // 保留草稿, 仅在用户核对后使用同一 MAC 的最新版本再次保存.
      if (cause instanceof DeviceHostnameChanged) {
        setConflict(cause);
        onRefresh();
      } else {
        setFailure(message(cause));
      }
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>编辑主机名</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              <p className="wrap-anywhere">{device.hostname && device.hostname + " · "}{device.mac.toUpperCase()}</p>
              {current ? (
                <TextField aria-label="设备主机名" autoFocus fullWidth value={value} isReadOnly={busy}
                  isInvalid={!!invalid} onChange={name => { setDraft(name); setFailure(""); }}>
                  <Input autoComplete="off" autoCapitalize="none" spellCheck="false" placeholder="自动识别" />
                  {invalid ? <FieldError>{invalid}</FieldError> : (
                    <p className="text-xs text-muted">OpenWrt 按 MAC 地址分配主机名. 留空保存可恢复自动识别.</p>
                  )}
                </TextField>
              ) : !error && <Spinner className="mx-auto my-3" />}
              {conflict && (
                <div className="flex flex-col gap-1 text-sm">
                  <p className="wrap-anywhere">当前主机名 <strong>{current?.hostname || "自动识别"}</strong></p>
                  <p role="alert" className="text-danger">{message(conflict)}</p>
                </div>
              )}
              {(error || failure) && <p role="alert" className="text-sm text-danger">{error || failure}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              {error ? <Button type="button" onPress={retry}>重新加载</Button> : (
                <Button type="submit" isPending={busy} isDisabled={disabled}>
                  {busy && <Spinner color="current" size="sm" />}{conflict ? "确认保存" : "保存"}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
