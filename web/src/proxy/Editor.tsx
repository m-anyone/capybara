import { Button, Form, Modal, Spinner } from "@heroui/react";
import { type FormEvent, type ReactNode } from "react";
import type { ProxyChange } from "../api/proxy";
import type { ProxyPanel } from "./useProxy";

export interface DialogProps {
  panel: ProxyPanel;
  close: () => void;
}

interface Props extends DialogProps {
  title: string;
  action?: string;
  danger?: boolean;
  disabled?: boolean;
  command: ProxyChange;
  children: ReactNode;
  wide?: boolean;
}

export function Editor({ panel, close, title, action = "保存", danger, disabled, command, children, wide }: Props) {
  const { busy, error, save } = panel;
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!disabled && !busy && await save(command)) close();
  }
  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) close(); }}>
      <Modal.Container placement="center" size={wide ? "lg" : "md"} scroll="inside">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{title}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-4 wrap-anywhere text-sm">
              {children}
              {error && <p role="alert" className="text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={close}>取消</Button>
              <Button type="submit" variant={danger ? "danger" : "primary"} isDisabled={disabled} isPending={busy}>
                {busy && <Spinner size="sm" color="current" />}{action}
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
