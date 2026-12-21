import { Button, FieldError, Form, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useCallback, useState, type FormEvent } from "react";
import { DeviceIPChanged, deviceIPError, loadDeviceIP, saveDeviceIP } from "../api/deviceIP";
import type { Device } from "../api/devices";
import { validIPv4 } from "../api/ipv4";
import { message, SessionError } from "../api/session";
import { useSetting } from "../hooks/useSetting";
import { DeviceLabel } from "./DeviceLabel";
import type { SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  onClose: () => void;
  onRefresh: () => void;
  onChange: SessionExpired;
}

export function DeviceIPDialog({ device, onClose, onRefresh, onChange }: Props) {
  const read = useCallback((signal: AbortSignal) => loadDeviceIP(device.mac, signal), [device.mac]);
  const { saved: current, error, retry, apply, clear, invalidate } = useSetting(read, onChange);
  const [draft, setDraft] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState("");
  const [conflict, setConflict] = useState("");
  const addresses = device.addresses.filter(validIPv4);
  // UCI 绑定优先. 设备刚切换网络时列表可能还有旧地址, 只预填可用于当前子网的 IPv4.
  const value = draft ?? (current?.ip || addresses.find(ip => current && !deviceIPError(ip, current.subnets)) || "");
  const available = !!current?.subnets.length;
  const invalid = current && available && value !== current.ip ? deviceIPError(value, current.subnets) : "";
  const disabled = !current || !!invalid || value === current.ip || (!available && !!value);
  const clearing = current?.ip && value === "";

  function edit(ip: string) {
    setDraft(ip);
    setFailure("");
  }

  function reload() {
    clear();
    setFailure("");
    setConflict("");
    retry();
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || disabled) return;
    setBusy(true);
    setFailure("");
    try {
      const result = await saveDeviceIP({ ...current, ip: value });
      if (!result) return onChange(null);
      onRefresh();
      onClose();
    } catch (cause) {
      if (cause instanceof DeviceIPChanged) {
        // 预填值也是本次提交的草稿. 用最新网段重新校验, 保留用户决定并等待再次确认.
        setDraft(value);
        setConflict(message(cause));
        apply(cause.current);
        onRefresh();
      } else if (cause instanceof SessionError && (cause.status === 416 || cause.status === 0)) {
        // 切换网络后服务端可能拒绝原网段. 重新读取可用网段, 保留待核对的输入.
        setDraft(value);
        invalidate(cause);
      } else {
        setFailure(message(cause));
      }
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{current?.ip ? "编辑固定 IP" : "设置固定 IP"}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              <div className="flex flex-col gap-1 wrap-anywhere">
                <DeviceLabel device={device} />
                <p className="text-sm text-muted">{device.online ? "当前 IPv4 " + (addresses.join(", ") || "暂无")
                  : "上次 IPv4 " + (device.lastAddresses?.filter(validIPv4).join(", ") || "暂无")}</p>
              </div>
              {current ? (
                <>
                  <TextField fullWidth value={value} isReadOnly={busy || !available} isInvalid={!!invalid} onChange={edit}>
                    <Label>固定 IPv4 地址</Label>
                    <Input autoComplete="off" inputMode="decimal" spellCheck="false" placeholder={current.ip ? "自动分配" : "输入 IPv4 地址"} />
                    {invalid && <FieldError>{invalid}</FieldError>}
                  </TextField>
                  {(current.ip || conflict) && (
                    <div className="flex flex-wrap items-center justify-between gap-1 text-sm">
                      <span>当前固定 IP <strong>{current.ip || "自动分配"}</strong></span>
                      {current.ip && <Button type="button" size="sm" variant="secondary" isDisabled={busy}
                        onPress={() => edit(clearing ? current.ip : "")}>{clearing ? "撤销" : "取消固定"}</Button>}
                    </div>
                  )}
                  {conflict && <p role="alert" className="text-sm text-danger">{conflict}</p>}
                  {available ? (
                    <div className="text-sm">
                      <p className="text-muted">可用网段</p>
                      {current.subnets.map(({ cidr, gateway }) => (
                        <div key={gateway} className="flex flex-wrap justify-between gap-x-2">
                          <span>{cidr}</span><span>网关 {gateway}</span>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <p className="text-sm text-warning">暂无可用网段, 请检查设备连接和 DHCP 配置.{current.ip && " 仍可取消固定."}</p>
                  )}
                  <p className="text-sm text-muted">
                    请将设备设为通过 DHCP 自动获取 IP. 保存后请重新连接或续租.
                    {device.connection === "wifi" && " 私有 WiFi 地址变化后需按新 MAC 地址重新绑定."}
                  </p>
                </>
              ) : !error && <Spinner className="mx-auto my-3" />}
              {(error || failure) && <p role="alert" className="text-sm text-danger">{error || failure}</p>}
            </Modal.Body>
            <Modal.Footer>
              <Button type="button" variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
              {error || (current && !available && !current.ip) ? <Button type="button" onPress={reload}>重新加载</Button> : (
                <Button type="submit" isPending={busy} isDisabled={disabled}>
                  {busy && <Spinner color="current" size="sm" />}{clearing ? "确认取消固定" : conflict ? "确认保存" : "保存"}
                </Button>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
