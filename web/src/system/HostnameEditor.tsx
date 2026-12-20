import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useEffect, useEffectEvent, useState, type FormEvent } from "react";
import { loadHostname, type HostnameSnapshot } from "../api/hostname";
import { message, SessionError, validHostname, type Session } from "../api/session";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";

interface Props {
  session: Session;
  onChange: (session: Session | null) => void;
  onSave: (name: string, expected: HostnameSnapshot) => Promise<void>;
}

function validationError(name: string) {
  if (!name) return "请输入名称";
  if (name.length > 63) return "最多输入 63 个字符";
  if (/^-|-$/.test(name)) return "请用英文字母或数字开头和结尾";
  return validHostname(name) ? "" : "请使用英文字母, 数字或连字符 (-)";
}

export function HostnameEditor(props: Props) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="secondary" size="sm" aria-label="编辑设备名" onPress={() => setOpen(true)}>
        <Icon name="edit" />编辑
      </Button>
      {open && <HostnameDialog {...props} onClose={() => setOpen(false)} />}
    </>
  );
}

function HostnameDialog({ session, onChange, onSave, onClose }: Props & { onClose: () => void }) {
  const { saved, error, retry, invalidate } = useSetting(loadHostname, onChange);
  const [draft, setDraft] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const [conflict, setConflict] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const value = draft ?? saved?.hostname ?? "";
  const invalid = validationError(value);
  const unchanged = value === saved?.hostname && value === saved.configured;
  const mismatch = saved && saved.hostname !== saved.configured;

  // 系统页停止了状态轮询. 打开弹窗或处理冲突时, 将新读到的运行名同步到各页.
  const sync = useEffectEvent((hostname: string) => {
    if (session.system.hostname !== hostname) onChange({ ...session, system: { ...session.system, hostname } });
  });
  useEffect(() => { if (saved) sync(saved.hostname); }, [saved]);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!saved || busy || invalid || unchanged) return;
    setBusy(true);
    setFailure("");
    try {
      await onSave(value, saved);
      onClose();
    } catch (cause) {
      const status = cause instanceof SessionError ? cause.status : 0;
      // 结果待确认时锁定目标和原快照. 发生冲突时保留草稿, 读取最新值后再由用户确认.
      setUncertain(status === 409);
      if (status === 412) {
        setDraft(value);
        setConflict(true);
        invalidate(cause);
      } else {
        setFailure(message(cause));
      }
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
            <Modal.Header className="pb-2"><Modal.Heading>编辑设备名</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              {saved && (conflict || mismatch) && (
                <div className="text-sm wrap-anywhere">
                  <p>当前运行名称 {saved.hostname}</p>
                  {mismatch && <p className="text-warning">已保存名称 {saved.configured || "未设置"}</p>}
                </div>
              )}
              {(saved || draft !== undefined) && (
                <TextField aria-label="设备名" name="hostname" fullWidth autoFocus value={value}
                  isReadOnly={!saved || busy || uncertain} isInvalid={!!invalid}
                  onChange={next => { setDraft(next); setFailure(""); }}>
                  <Input autoComplete="off" autoCapitalize="none" spellCheck="false" />
                  {invalid ? <FieldError>{invalid}</FieldError> : (
                    <p className="text-xs text-muted">1-63 个字符, 支持英文字母, 数字和连字符 (-). 首尾使用字母或数字.</p>
                  )}
                </TextField>
              )}
              {!saved && !error && <Spinner className="mx-auto my-3" />}
              {(error || failure) && <p className="text-sm text-danger wrap-anywhere">{error || failure}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              {error ? <Button type="button" onPress={retry}>重新加载</Button> : saved && (
                <Button type="submit" isPending={busy} isDisabled={unchanged || !!invalid}>
                  {busy && <Spinner size="sm" color="current" />}{uncertain ? "重试" : "保存"}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
