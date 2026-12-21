import { Button, Card, Modal, Spinner } from "@heroui/react";
import { useState } from "react";
import type { FirmwareStatus } from "../../api/firmware";
import { Icon } from "../../components/Icon";
import { ServiceSetupButton } from "../../components/ServiceSetup";
import { capacity } from "../../format";
import { useFirmware } from "./useFirmware";

// 目标值是 ext4 文件系统的总块容量, 包含元数据占用的空间.
function RootCapacity({ bytes }: { bytes: number }) {
  return <>升级时会保留根文件系统原有容量 <span className="whitespace-nowrap">{capacity(bytes)}</span> (含文件系统开销).</>;
}

function Progress({ state, latest, needsSetup, size, queueAhead, reason }: FirmwareStatus) {
  switch (state) {
    case "checking": return "正在检查当前分支的固件更新...";
    case "current": return "已是当前分支的最新版本";
    case "available": return <>
      可更新至 {latest}. {needsSetup
        ? "下载固件需要安装 OpenWrt 升级工具 owut."
        : "下载时 owut 会将设备型号和软件包清单发送给固件构建服务."}
    </>;
    case "installingTool": return "正在安装 owut, 完成后可下载固件";
    case "downloading":
      if (size) return <>正在下载 {latest} · 已下载 {capacity(size)}</>;
      if (queueAhead !== undefined) return <>
        等待构建 {latest}, {queueAhead === 0 ? "已排到队首" : `前面还有 ${queueAhead} 个任务`}. 可稍后返回查看.
      </>;
      return <>正在构建和下载 {latest}</>;
    case "ready": return <>已下载并校验 {latest}{size ? ` · ${capacity(size)}` : ""}</>;
    case "installing": return <>正在安装 {latest} 并重启路由器. 请保持供电, 重启后重新登录.</>;
    case "unsupported": return reason || "当前系统暂时无法在线更新固件";
    case "failed": return reason || "固件更新失败, 请重新检查";
  }
}

type Update = ReturnType<typeof useFirmware>;

function Install({ status, run }: { status: FirmwareStatus; run: Update["run"] }) {
  // 确认操作始终提交弹窗打开时的快照, 由服务端核对同一份固件.
  const [snapshot, setSnapshot] = useState<FirmwareStatus>();
  return (
    <Modal isOpen={!!snapshot} onOpenChange={open => setSnapshot(open ? status : undefined)}>
      <Button size="sm"><Icon name="power" />安装并重启</Button>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="md">
          <Modal.Dialog>
            <Modal.Header><Modal.Heading>安装 OpenWrt 更新</Modal.Heading></Modal.Header>
            <Modal.Body>
              <p>确认将 OpenWrt 从 {snapshot?.current} 更新至 {snapshot?.latest} 并重启路由器?</p>
              {snapshot?.rootBytes !== undefined && <p><RootCapacity bytes={snapshot.rootBytes} /></p>}
              <p>请先备份重要数据. sysupgrade 会保留系统配置, 其他文件可能丢失.</p>
              <p>升级期间网络会暂时中断. 请保持路由器供电, 重启后重新登录.</p>
            </Modal.Body>
            <Modal.Footer>
              <Button variant="secondary" onPress={() => setSnapshot(undefined)}>取消</Button>
              <Button variant="danger" onPress={() => snapshot && run("install", snapshot)}>确认安装并重启</Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

function Action({ status, busy, error, run }: Update) {
  if (error) return <Button size="sm" variant="secondary" onPress={() => run()}>重新加载</Button>;
  if (status?.state === "installingTool" || (status?.state === "available" && status.needsSetup)) {
    return <ServiceSetupButton size="sm" busy={busy} onPress={() => run("setup", status)} action="安装并启用" />;
  }
  if (!status || busy) return <Spinner size="sm" aria-label="正在获取固件更新状态" className="justify-self-end max-[681px]:row-start-1 max-[681px]:col-start-2" />;
  if (status.state === "unsupported") return null;
  if (status.state === "ready" || status.state === "available") {
    const ready = status.state === "ready";
    return (
      <div className="update-actions">
        <Button size="sm" variant="secondary" onPress={() => run("check", status)}>
          {ready ? "清除并重新检查" : "重新检查"}
        </Button>
        {ready ? <Install status={status} run={run} /> : (
          <Button size="sm" onPress={() => run("download", status)}><Icon name="download" />下载更新</Button>
        )}
      </div>
    );
  }
  return (
    <Button size="sm" variant="secondary" onPress={() => run("check", status)}>
      <Icon name="refresh" />{status.state === "failed" ? "重新检查" : "检查更新"}
    </Button>
  );
}

export function FirmwareRow({ onChange }: { onChange: (session: null) => void }) {
  const update = useFirmware(onChange);
  const { status, notice, error } = update;
  return (
    <div className="system-row">
      <Card.Title><Icon name="refresh" />OpenWrt 更新</Card.Title>
      <p role="status" className="flex flex-col gap-1">
        {status?.current}
        {!error && status && status.state !== "idle" && (
          <span className={status.state === "failed" ? "text-danger" : "text-muted"}><Progress {...status} /></span>
        )}
        {!error && status?.rootBytes !== undefined && status.state === "available" && (
          <span className="text-muted">下载固件时会同时准备 ext4 扩容工具.</span>
        )}
        {!error && status?.rootBytes !== undefined && status.state === "ready" && (
          <span className="text-muted"><RootCapacity bytes={status.rootBytes} /></span>
        )}
        {(error || notice) && <span role="alert" className="text-danger">{error || notice}</span>}
      </p>
      <Action {...update} />
    </div>
  );
}
