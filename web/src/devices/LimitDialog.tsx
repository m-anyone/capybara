import { Button, Form, InputGroup, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import type { Device } from "../api/devices";
import { formatMbps, parseMbps, type DeviceLimit } from "../api/limits";

interface Props {
  device: Device;
  limit?: DeviceLimit;
  active: boolean;
  offloading: boolean;
  busy: boolean;
  error: string;
  onClose: () => void;
  onSave: (upload: number, download: number) => void;
}

const fields = [["download", "下载限速"], ["upload", "上传限速"]] as const;

export function LimitDialog({ device, limit, active, offloading, busy, error, onSave, onClose }: Props) {
  const [draft, setDraft] = useState({
    download: formatMbps(limit?.download ?? 0),
    upload: formatMbps(limit?.upload ?? 0),
  });
  const download = parseMbps(draft.download);
  const upload = parseMbps(draft.upload);
  const invalid = download === null || upload === null;
  // 规则未生效时允许重新应用相同的限速值.
  const unchanged = (!limit || active) && download === (limit?.download ?? 0) && upload === (limit?.upload ?? 0);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!invalid && !busy && !unchanged) onSave(upload, download);
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog className="limit-dialog">
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{limit ? "修改限速" : "设置限速"}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              <p className="wrap-anywhere">{device.hostname || "未知设备"} · {device.mac.toUpperCase()}</p>
              {fields.map(([key, label]) => (
                <TextField key={key} fullWidth autoFocus={key === "download"} isReadOnly={busy}
                  isInvalid={parseMbps(draft[key]) === null} value={draft[key]}
                  onChange={value => setDraft({ ...draft, [key]: value })}>
                  <Label>{label}</Label>
                  <InputGroup fullWidth>
                    <InputGroup.Input inputMode="decimal" placeholder="不限" autoComplete="off" />
                    <InputGroup.Suffix>Mbps</InputGroup.Suffix>
                  </InputGroup>
                </TextField>
              ))}
              <p className={invalid ? "text-danger" : "text-muted"}>
                0 或留空表示不限速. 最高 10000 Mbps, 最多 3 位小数.
              </p>
              {offloading && <p>已开启流量分载, 可能影响限速效果.</p>}
              {error && <p className="text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              <Button type="submit" isPending={busy} isDisabled={invalid || unchanged}>
                {busy && <Spinner size="sm" color="current" />}保存
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
