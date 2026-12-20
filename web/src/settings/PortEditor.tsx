import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { message, SessionError } from "../api/session";
import { savePort, validPort } from "../api/settings";
import { Icon } from "../components/Icon";
import { PortResult } from "./PortResult";

interface Props {
  port: number;
  onReload: () => void;
  onChange: (session: null) => void;
}

export function PortEditor({ port, onChange, onReload }: Props) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(String(port));
  const [phase, setPhase] = useState<"edit" | "stale" | "saving" | "done" | "check">("edit");
  const [error, setError] = useState("");
  const next = Number(draft);
  const invalid = !/^\d{1,5}$/.test(draft) || !validPort(next);
  const saving = phase === "saving";
  const finished = phase === "done" || phase === "check";

  function changeOpen(value: boolean) {
    if (saving || finished) return;
    if (value) {
      setDraft(String(port));
      setError("");
    }
    if (!value && phase === "stale") onReload();
    setOpen(value);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (phase !== "edit" || invalid || next === port) return;
    setPhase("saving");
    setError("");
    try {
      if (!await savePort(next, port)) return onChange(null);
      setPhase("done");
    } catch (cause) {
      // 服务切换可能提前断开旧连接. 结果未知时引导用户核对地址.
      if (!(cause instanceof SessionError) || cause.status === 0) return setPhase("check");
      setError(message(cause));
      setPhase(cause.status === 412 ? "stale" : "edit");
    }
  }

  return (
    <Modal isOpen={open} onOpenChange={changeOpen}>
      <Button variant="secondary" size="sm" aria-label="编辑运行端口"><Icon name="edit" />编辑</Button>
      <Modal.Backdrop isDismissable={!saving && !finished} isKeyboardDismissDisabled={saving || finished}>
        <Modal.Container placement="center" size="md">
          <Modal.Dialog>
            <Form onSubmit={submit}>
              <Modal.Header><Modal.Heading>{finished ? "访问卡皮巴拉" : "编辑运行端口"}</Modal.Heading></Modal.Header>
              <Modal.Body className="flex flex-col gap-3">
                {finished ? <PortResult port={next} uncertain={phase === "check"} /> : (
                  <>
                    <TextField aria-label="运行端口" fullWidth autoFocus value={draft} isReadOnly={saving || phase === "stale"}
                      isInvalid={invalid} onChange={value => { setDraft(value); setError(""); }}>
                      <Input inputMode="numeric" autoComplete="off" />
                      {invalid && <FieldError>请输入 1 到 65535 之间的整数</FieldError>}
                    </TextField>
                    <p className="text-sm text-muted">保存后请使用新端口访问. 使用代理或端口转发时请同步更新映射.</p>
                    {error && <p role="alert" className="text-sm text-danger">{error}</p>}
                  </>
                )}
              </Modal.Body>
              <Modal.Footer>
                {finished ? <Button type="button" onPress={() => location.reload()}>刷新原页面</Button> :
                  phase === "stale" ? <Button type="button" onPress={() => changeOpen(false)}>重新加载</Button> : (
                  <>
                    <Button type="button" variant="secondary" isDisabled={saving} onPress={() => changeOpen(false)}>取消</Button>
                    <Button type="submit" isPending={saving} isDisabled={next === port || invalid}>
                      {saving && <Spinner size="sm" color="current" />}保存
                    </Button>
                  </>
                )}
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
