import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { noteError, saveDeviceNote, type Device } from "../api/devices";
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
  const invalid = noteError(note);
  const disabled = !!invalid || note.trim() === device.note;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    try {
      const result = await saveDeviceNote(device.mac, note);
      if (!result) return onChange(null);
      onSave(result.mac, result.note);
      onClose();
    } catch (cause) {
      setError(message(cause));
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
                  <p className="text-xs text-muted">{device.note && "留空保存可清除备注. "}{[...note.trim()].length}/64</p>
                )}
              </TextField>
              {error && <p className="text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="secondary" type="button" isDisabled={busy} onPress={onClose}>取消</Button>
              <Button type="submit" isPending={busy} isDisabled={disabled}>
                {busy && <Spinner color="current" size="sm" />}保存
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
