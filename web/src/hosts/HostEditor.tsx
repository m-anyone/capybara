import { Button, Form, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { hostError, normalizeHost, type Host } from "../api/hosts";
import { message, SessionError } from "../api/session";

export type Edit = { kind: "add" } | { kind: "edit" | "delete"; original: Host };

interface Props {
  edit: Edit;
  hosts: Host[];
  onClose: () => void;
  onReload: () => Promise<void>;
  onSave: (hosts: Host[]) => Promise<void>;
}

export function HostEditor({ edit, hosts, onClose, onReload, onSave }: Props) {
  // 重新加载后行号可能变化. 只有原域名和地址都匹配时才能继续编辑或删除.
  const original = edit.kind === "add" ? undefined : edit.original;
  const index = original ? hosts.findIndex(h => h.name === original.name && h.ip === original.ip) : hosts.length;
  const missing = index < 0;
  const deleting = edit.kind === "delete";
  const [draft, setDraft] = useState<Host>(original ?? { name: "", ip: "" });
  const [busy, setBusy] = useState(false);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState("");
  const host = normalizeHost(draft);
  const invalid = hostError(draft, hosts.filter((_, i) => i !== index));
  const unchanged = host.name === original?.name && host.ip === original?.ip;
  const disabled = missing || (!deleting && (!!invalid || unchanged));
  const showInvalid = !!draft.name && (!host.name || !!draft.ip);
  const title = deleting ? "删除 host" : original ? "编辑 host" : "添加 host";

  function change(patch: Partial<Host>) {
    setDraft({ ...draft, ...patch });
    setError("");
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || stale || disabled) return;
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
      setStale(cause instanceof SessionError && cause.status === 412);
      setError(message(cause));
      setBusy(false);
    }
  }

  async function reload() {
    if (busy) return;
    setBusy(true);
    try {
      // 只更新列表和版本. 保留弹窗草稿, 由用户再次确认提交.
      await onReload();
      setStale(false);
      setError("");
    } catch (cause) {
      setError(message(cause));
    } finally {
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
              {deleting ? !missing && (
                <p className="wrap-anywhere">确认删除 {draft.name} 到 {draft.ip} 的映射?</p>
              ) : (
                <>
                  <TextField fullWidth autoFocus value={draft.name} isReadOnly={busy || stale || missing}
                    onChange={name => change({ name })}>
                    <Label>域名</Label>
                    <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="nas.lan" />
                  </TextField>
                  <TextField fullWidth value={draft.ip} isReadOnly={busy || stale || missing} onChange={ip => change({ ip })}>
                    <Label>IP 地址</Label>
                    <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="IPv4 或 IPv6" />
                  </TextField>
                  {!missing && showInvalid && invalid && <p className="text-sm text-danger">{invalid}</p>}
                </>
              )}
              {missing && <p className="text-sm text-danger">原记录已被修改或删除, 请关闭弹窗后核对最新列表.</p>}
              {error && <p className="text-sm text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>{missing ? "关闭" : "取消"}</Button>
              {stale ? (
                <Button type="button" onPress={reload} isPending={busy}>
                  {busy && <Spinner size="sm" color="current" />}重新加载
                </Button>
              ) : !missing && (
                <Button type="submit" variant={deleting ? "danger" : "primary"} isDisabled={disabled} isPending={busy}>
                  {busy && <Spinner size="sm" color="current" />}{deleting ? "确认删除" : "保存并应用"}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
