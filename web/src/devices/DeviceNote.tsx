import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { DeviceNoteChanged, noteError, saveDeviceNote, type Device } from "../api/devices";
import { message } from "../api/session";
import type { DeviceList, SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  onClose: () => void;
  onChange: SessionExpired;
  onSave: DeviceList["saved"];
}

export function DeviceNote({ device, onClose, onChange, onSave }: Props) {
  const [note, setNote] = useState(device.note);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [conflict, setConflict] = useState<DeviceNoteChanged>();
  const expected = conflict?.current ?? device.note;
  const invalid = noteError(note);
  const disabled = !!invalid || note.trim() === expected;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    setError("");
    try {
      const result = await saveDeviceNote(device.mac, note, expected);
      if (!result) return onChange(null);
      onSave(result.mac, result.note);
      onClose();
    } catch (cause) {
      // 更新列表和下次确认使用的原值, 保留草稿. 再次冲突时继续以服务端原值核对.
      if (cause instanceof DeviceNoteChanged) {
        setConflict(cause);
        onSave(device.mac, cause.current);
      } else {
        setError(message(cause));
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
            <Modal.Header><Modal.Heading>{device.note ? "编辑备注" : "添加备注"}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              <p className="wrap-anywhere">{device.hostname && device.hostname + " · "}{device.mac.toUpperCase()}</p>
              <TextField aria-label="设备备注" fullWidth autoFocus value={note} isReadOnly={busy}
                isInvalid={!!invalid} onChange={value => { setNote(value); setError(""); }}>
                <Input autoComplete="off" placeholder="例如 客厅电视" />
                {invalid ? <FieldError>{invalid}</FieldError> : (
                  <p className="text-xs text-muted">{expected && "留空保存可清除备注. "}{[...note.trim()].length}/64</p>
                )}
              </TextField>
              {conflict && (
                <div className="flex flex-col gap-1">
                  <p className="wrap-anywhere text-sm">当前备注 <strong>{expected || "已清空"}</strong></p>
                  <p role="alert" className="text-sm text-danger">{message(conflict)}</p>
                </div>
              )}
              {error && <p role="alert" className="text-sm text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="secondary" type="button" isDisabled={busy} onPress={onClose}>取消</Button>
              <Button type="submit" isPending={busy} isDisabled={disabled}>
                {busy && <Spinner color="current" size="sm" />}{conflict ? "确认保存" : "保存"}
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
