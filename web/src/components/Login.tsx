import { Button, FieldError, Form, InputGroup, Label, Spinner, TextField } from "@heroui/react";
import { useState, useRef, type FormEvent } from "react";
import { login, message, type Session } from "../api/session";
import { Icon } from "./Icon";

interface Props {
  onLogin: (session: Session) => void;
  initialError: string;
}

export function Login({ onLogin, initialError }: Props) {
  const password = useRef<HTMLInputElement>(null);
  const [visible, setVisible] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(initialError);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const field = password.current;
    if (busy || !field?.value) return;
    setBusy(true);
    setError("");
    try {
      onLogin(await login(field.value));
    } catch (cause) {
      setError(message(cause));
      setVisible(false);
      field.focus();
      field.select();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Form aria-label="登录" method="post" action="/api/session" onSubmit={submit} aria-busy={busy}>
      <input hidden name="username" autoComplete="username" value="root" readOnly />
      <TextField className="password-field" name="password" type={visible ? "text" : "password"}
        isRequired isReadOnly={busy} isInvalid={error ? true : undefined}
        autoComplete="current-password" onChange={() => setError("")}>
        <Label className="font-semibold">root 密码</Label>
        <InputGroup fullWidth>
          <InputGroup.Prefix><Icon name="lock" /></InputGroup.Prefix>
          <InputGroup.Input ref={password} autoCapitalize="none" spellCheck="false" placeholder="请输入密码" />
          <InputGroup.Suffix>
            <Button type="button" variant="ghost" isIconOnly aria-label={visible ? "隐藏密码" : "显示密码"}
              onPress={() => setVisible(!visible)}>
              <Icon name={visible ? "eyeOff" : "eye"} />
            </Button>
          </InputGroup.Suffix>
        </InputGroup>
        <div className="feedback" role="alert">
          <FieldError>{error || "请输入密码"}</FieldError>
        </div>
      </TextField>
      <Button fullWidth size="lg" isPending={busy} type="submit">
        {busy ? "正在登录" : "登录"}
        {busy ? <Spinner size="sm" color="current" aria-hidden /> : <Icon name="arrow" />}
      </Button>
    </Form>
  );
}
