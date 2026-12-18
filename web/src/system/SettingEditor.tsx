import { Button, FieldError, Form, Input, Modal, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { message, validHostname } from "../api/session";
import { Icon } from "../components/Icon";
import { TimezonePicker } from "./TimezonePicker";

type Props = {
  value: string;
  onSave: (value: string) => Promise<void>;
} & ({ field: "hostname" } | { field: "timezone"; zones: string[] });

function validationError(name: string) {
  if (!name) return "请输入名称";
  if (name.length > 63) return "最多输入 63 个字符";
  if (/^-|-$/.test(name)) return "请用英文字母或数字开头和结尾";
  return validHostname(name) ? "" : "请使用英文字母, 数字或连字符 (-)";
}

export function SettingEditor(props: Props) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(props.value);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const timezone = props.field === "timezone";
  const title = timezone ? "编辑系统时区" : "编辑设备名";
  const invalid = timezone ? !props.zones.includes(draft) : !validHostname(draft);
  const unchanged = draft === props.value;

  function edit(value: string) {
    setDraft(value);
    setFailure("");
  }

  function changeOpen(next: boolean) {
    if (busy) return;
    if (next) edit(props.value);
    setOpen(next);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || unchanged || invalid) return;
    setBusy(true);
    setFailure("");
    try {
      await props.onSave(draft);
      setOpen(false);
    } catch (cause) {
      setFailure(message(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal isOpen={open} onOpenChange={changeOpen}>
      <Button variant="secondary" size="sm" aria-label={title}>
        <Icon name="edit" />编辑
      </Button>
      <Modal.Backdrop isDismissable={!busy} isKeyboardDismissDisabled={busy}>
        <Modal.Container placement="center" size="md">
          <Modal.Dialog>
            <Form onSubmit={submit}>
              <Modal.Header className="pb-2"><Modal.Heading>{title}</Modal.Heading></Modal.Header>
              <Modal.Body>
                {timezone ? (
                  <>
                    <TimezonePicker zones={props.zones} value={draft} busy={busy} onChange={edit} />
                    <p className="mt-2 text-xs text-muted">重启计划将按新时区的本地时间执行.</p>
                  </>
                ) : (
                  <TextField aria-label="设备名" name="hostname" fullWidth autoFocus value={draft} isReadOnly={busy}
                    isInvalid={invalid} onChange={edit}>
                    <Input autoComplete="off" autoCapitalize="none" spellCheck="false" />
                    {invalid ? <FieldError>{validationError(draft)}</FieldError> : (
                      <p className="text-xs text-muted">1-63 个字符, 支持英文字母, 数字和连字符 (-). 首尾使用字母或数字.</p>
                    )}
                  </TextField>
                )}
                {failure && <p className="mt-2 text-danger">{failure}</p>}
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" variant="secondary" isDisabled={busy} onPress={() => changeOpen(false)}>取消</Button>
                <Button type="submit" isPending={busy} isDisabled={unchanged || invalid}>
                  {busy && <Spinner size="sm" color="current" />}保存
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
