import { Button, FieldError, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useState } from "react";
import { DeviceBlockChanged, toggleDeviceBlock, type DeviceBlocks } from "../api/deviceBlocks";
import { noteError, type Device } from "../api/devices";
import { message } from "../api/session";
import type { DeviceList } from "./useDeviceList";

interface Props {
  list: DeviceList;
  target: Device | "list";
}

interface BlockedDevicesProps {
  devices: DeviceBlocks;
  list: DeviceList;
  pending: string;
  unblock: (mac: string) => void;
}

function BlockedDevices({ devices, list, pending, unblock }: BlockedDevicesProps) {
  if (!devices.size) return <p className="py-4 text-center text-muted">暂无拉黑设备</p>;
  // 离线后仍按名单中的 MAC 和备注展示, 在线设备额外补充主机名.
  const names = new Map(list.rows?.map(row => [row.mac, row.hostname]));
  return (
    <>
      <p>取消拉黑后, 设备仍需符合各 WiFi 的连接规则. 重载 WiFi 时连接可能短暂中断.</p>
      <ul className="divide-y divide-separator">
        {Array.from(devices, ([mac, note]) => {
          const name = names.get(mac) || list.blockNames.get(mac);
          return (
            <li key={mac} className="flex flex-wrap items-center justify-between gap-2 py-3">
              <div className="min-w-0 flex-1 basis-36 wrap-anywhere text-sm text-foreground" id={"blocked-" + mac}>
                <p className="font-medium">{name || mac.toUpperCase()}</p>
                {name && <p className="text-xs text-muted">{mac.toUpperCase()}</p>}
                {note && <p className="mt-1">{note}</p>}
              </div>
              <Button variant="secondary" size="sm" aria-describedby={"blocked-" + mac}
                isDisabled={!!pending && pending !== mac} isPending={pending === mac} onPress={() => unblock(mac)}>
                {pending === mac && <Spinner size="sm" color="current" />}取消拉黑
              </Button>
            </li>
          );
        })}
      </ul>
    </>
  );
}

export function DeviceBlocksDialog({ list, target }: Props) {
  const { blocks, closeBlocks } = list;
  const { saved, error, retry } = blocks;
  const [pending, setPending] = useState("");
  const [conflict, setConflict] = useState("");
  const busy = !!pending;
  const device = target === "list" ? undefined : target;
  const blocked = device && saved?.has(device.mac);
  // 设备备注仅用作初始值, 刷新名单和重试保留本次拉黑的草稿.
  const [note, setNote] = useState(device?.note ?? "");
  const invalid = noteError(note);

  async function save(mac: string) {
    const expectedBlocked = target === "list";
    if (busy || invalid || !saved || saved.has(mac) !== expectedBlocked) return;
    if (device) list.rememberBlocked(device);
    setPending(mac);
    setConflict("");
    try {
      const result = await toggleDeviceBlock(mac, expectedBlocked, saved.get(mac) ?? note);
      blocks.apply(result);
      if (!result) return;
      list.refresh();
      if (device) closeBlocks();
    } catch (cause) {
      // 两端操作同一 MAC 时展示最新状态. 无线重载可能中断请求, 先回读名单再允许重试.
      if (cause instanceof DeviceBlockChanged) {
        blocks.apply(cause.current);
        setConflict(message(cause));
        list.refresh();
      } else {
        blocks.invalidate(cause);
      }
    } finally {
      setPending("");
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) closeBlocks(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{device ? "拉黑设备" : "拉黑名单"}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3">
            {device && (
              <div className="wrap-anywhere text-foreground">
                <strong>{device.hostname || "未知设备"}</strong>
                <p className="text-sm text-muted">{device.mac.toUpperCase()}</p>
              </div>
            )}
            {(error || conflict) && <p role="alert" className="text-sm text-danger">{error || conflict}</p>}
            {!error && !saved && <Spinner className="mx-auto my-3" />}
            {saved && !device && <BlockedDevices devices={saved} list={list} pending={pending} unblock={save} />}
            {device && blocked && (
              <div className="wrap-anywhere">
                <p>这台设备已在拉黑名单中.</p>
                {saved?.get(device.mac) && <p className="text-foreground">拉黑备注 {saved.get(device.mac)}</p>}
              </div>
            )}
            {device && saved && !blocked && (
              <>
                <TextField fullWidth value={note} onChange={setNote} isInvalid={!!invalid} isReadOnly={busy}>
                  <Label>拉黑备注</Label>
                  <Input autoComplete="off" placeholder="可选, 例如 陌生设备" />
                  {invalid ? <FieldError>{invalid}</FieldError> : (
                    <p className="text-xs text-muted">独立保存, 取消拉黑时清除. {[...note.trim()].length}/64</p>
                  )}
                </TextField>
                <p className="text-foreground">拉黑后, 此 MAC 地址将无法连接路由器的任何 WiFi.</p>
                <p>请核对 MAC 地址, 避免误拉黑本机. 重载 WiFi 时连接可能短暂中断.</p>
              </>
            )}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={busy} onPress={closeBlocks}>{device && !blocked ? "取消" : "关闭"}</Button>
            {error ? <Button onPress={retry}>重新加载</Button> : device && saved && !blocked && (
              <Button variant="danger" isDisabled={!!invalid} isPending={busy} onPress={() => save(device.mac)}>
                {busy && <Spinner size="sm" color="current" />}确认拉黑
              </Button>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
