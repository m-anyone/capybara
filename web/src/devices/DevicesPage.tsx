import { Button, Card, Modal } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { DeviceAliasDialog } from "./DeviceAliasDialog";
import { DeviceBlocksDialog } from "./DeviceBlocksDialog";
import { DeviceForgetDialog } from "./DeviceForgetDialog";
import { DeviceHostnameDialog } from "./DeviceHostnameDialog";
import { DeviceIPDialog } from "./DeviceIPDialog";
import type { DeviceAction } from "./DeviceRow";
import { DeviceTable } from "./DeviceTable";
import type { DeviceList, SessionExpired } from "./useDeviceList";

const time = new Intl.DateTimeFormat("zh-CN", { timeStyle: "medium", hourCycle: "h23" });

function DeviceTools({ list }: { list: DeviceList }) {
  return (
    <div className="device-tools">
      <Button variant="secondary" aria-haspopup="dialog" onPress={() => list.setOfflineOpen(true)}>
        <Icon name="clock" />离线设备
        {list.offline && <small>{list.offline.length}</small>}
      </Button>
      <Button variant="secondary" aria-haspopup="dialog" onPress={() => list.showBlocks("list")}>
        <Icon name="block" />黑名单
      </Button>
    </div>
  );
}

export function DeviceActions({ list }: { list: DeviceList }) {
  return (
    <div className="status-actions">
      {list.updated && <time dateTime={list.updated.toISOString()}>{time.format(list.updated)} 更新</time>}
      <DeviceTools list={list} />
      <Button variant="secondary" aria-label="刷新" isPending={list.busy} onPress={() => { list.refresh(); list.blocks.retry(); }}>
        <Icon name="refresh" /><span>刷新</span>
      </Button>
    </div>
  );
}

export function DevicesPage({ list, onChange }: { list: DeviceList; onChange: SessionExpired }) {
  const [editing, setEditing] = useState<{ device: Device; field: DeviceAction }>();
  const table = { list, onChange, edit: (device: Device, field: DeviceAction) => setEditing({ device, field }) };
  return (
    <>
      <Card className="device-list">
        <DeviceTools list={list} />
        <DeviceTable {...table} rows={list.online} />
      </Card>
      {/* 离线弹窗保持挂载, 二级操作结束后保留搜索条件和展开的详情. */}
      {list.offlineOpen && (
        <Modal.Backdrop isOpen onOpenChange={list.setOfflineOpen}>
          <Modal.Container placement="center" size="lg" scroll="inside">
            <Modal.Dialog className="offline-devices">
              <Modal.Header><Modal.Heading>离线设备</Modal.Heading></Modal.Header>
              <Modal.Body className="text-foreground">
                <div className="device-list">
                  <DeviceTable {...table} rows={list.offline} offline />
                  <p className="text-xs text-muted">
                    距最后在线超过 90 天后, 自动清除连接记录, 别名, 设备名, 固定 IP, 代理设置和限速. 拉黑期间永久保留设备记录和配置. 流量统计单独保留.
                  </p>
                </div>
              </Modal.Body>
              <Modal.Footer>
                <Button variant="secondary" isPending={list.busy} onPress={list.refresh}>刷新</Button>
                <Button onPress={() => list.setOfflineOpen(false)}>关闭</Button>
              </Modal.Footer>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )}
      {editing?.field === "alias" && <DeviceAliasDialog device={editing.device} onSaved={list.applyAlias} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "hostname" && <DeviceHostnameDialog device={editing.device} onRefresh={list.refresh} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "ip" && <DeviceIPDialog device={editing.device} onRefresh={list.refresh} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {editing?.field === "forget" && <DeviceForgetDialog device={editing.device} list={list} onChange={onChange}
        onClose={() => setEditing(undefined)} />}
      {list.blockTarget && <DeviceBlocksDialog list={list} target={list.blockTarget} />}
    </>
  );
}
