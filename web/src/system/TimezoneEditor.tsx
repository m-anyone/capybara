import { Button, Form, Modal, Spinner } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { message } from "../api/session";
import { Icon } from "../components/Icon";
import { TimezonePicker } from "./TimezonePicker";

type Props = {
  value: string;
  zones: string[];
  onSave: (value: string) => Promise<void>;
};

export function TimezoneEditor(props: Props) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState(props.value);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const title = "编辑系统时区";
  const invalid = !props.zones.includes(draft);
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
                <TimezonePicker zones={props.zones} value={draft} busy={busy} onChange={edit} />
                <p className="mt-2 text-xs text-muted">重启计划将按新时区的本地时间执行.</p>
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
