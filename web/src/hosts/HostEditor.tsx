import { Button, Form, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { hostError, normalizeHost, type Host } from "../api/hosts";
import { message } from "../api/session";

export type Edit = { kind: "add" } | { kind: "edit" | "delete"; index: number };

interface Props {
  edit: Edit;
  hosts: Host[];
  onClose: () => void;
  onSave: (hosts: Host[]) => Promise<void>;
}

export function HostEditor({ edit, hosts, onClose, onSave }: Props) {
  const index = edit.kind === "add" ? hosts.length : edit.index;
  const original = hosts[index];
  const deleting = edit.kind === "delete";
  const [draft, setDraft] = useState<Host>(original ?? { name: "", ip: "" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const host = normalizeHost(draft);
  const invalid = hostError(draft, hosts.filter((_, i) => i !== index));
  const unchanged = host.name === original?.name && host.ip === original?.ip;
  const disabled = !deleting && (!!invalid || unchanged);
  const showInvalid = !!draft.name && (!host.name || !!draft.ip);
  const title = deleting ? "删除 host" : original ? "编辑 host" : "添加 host";

  function change(patch: Partial<Host>) {
    setDraft({ ...draft, ...patch });
    setError("");
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    setError("");
    try {
      // 保存成功后再替换页面记录, 失败时保留输入供修正.
      const next = hosts.slice();
      if (deleting) next.splice(index, 1);
      else next[index] = host;
      await onSave(next);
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
            <Modal.Header><Modal.Heading>{title}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-4">
              {deleting ? (
                <p className="wrap-anywhere">确认删除 {draft.name} 到 {draft.ip} 的映射?</p>
              ) : (
                <>
                  <TextField fullWidth autoFocus value={draft.name} isReadOnly={busy}
                    onChange={name => change({ name })}>
                    <Label>域名</Label>
                    <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="nas.lan" />
                  </TextField>
                  <TextField fullWidth value={draft.ip} isReadOnly={busy} onChange={ip => change({ ip })}>
                    <Label>IP 地址</Label>
                    <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="IPv4 或 IPv6" />
                  </TextField>
                  {showInvalid && invalid && <p className="text-sm text-danger">{invalid}</p>}
                </>
              )}
              {error && <p className="text-sm text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              <Button type="submit" variant={deleting ? "danger" : "primary"} isDisabled={disabled} isPending={busy}>
                {busy && <Spinner size="sm" color="current" />}{deleting ? "确认删除" : "保存并应用"}
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
