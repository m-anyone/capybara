import { Button, Chip, Modal, Spinner } from "@heroui/react";
import { useEffect, useState } from "react";
import { message, SessionError } from "../api/session";
import type { WiFiAPI, WiFiNetwork, WiFiRadio } from "../api/wifi";
import type { WiFiCheck } from "../api/wifiHealth";
import { CopyButton } from "../components/CopyButton";
import { radioName } from "./labels";

interface Props {
  api: WiFiAPI;
  network: WiFiNetwork;
  radios: WiFiRadio[];
  onClose: (stale: boolean) => void;
  onChange: (session: null) => void;
}

const labels = {
  bridge: "网桥与网关", dhcp: "DHCP 地址分配", dns: "DNS 解析", firewall: "防火墙", internet: "路由器公网连接",
};
const states = {
  pass: { text: "通过", color: "success" },
  fail: { text: "异常", color: "danger" },
  unknown: { text: "待确认", color: "warning" },
  skip: { text: "已跳过", color: "default" },
} as const;

function title(item: WiFiCheck, radios: WiFiRadio[]) {
  if (item.key !== "radio") return labels[item.key];
  const radio = radios.find(r => r.id === item.radio);
  return (radio ? radioName(radio, radios) : item.radio) + " 无线";
}

function summary(checks: WiFiCheck[]) {
  const failures = checks.filter(c => c.status === "fail").length;
  const unknown = checks.filter(c => c.status === "unknown").length;
  const passed = checks.filter(c => c.status === "pass").length;
  if (failures) return failures + " 项异常" + (unknown ? ", " + unknown + " 项待确认" : "");
  if (unknown) return unknown + " 项待确认";
  return passed === checks.length ? "路由器检查通过" : passed + " 项通过, " + (checks.length - passed) + " 项跳过";
}

function HealthReport({ network, radios, checks }: Pick<Props, "network" | "radios"> & { checks: WiFiCheck[] }) {
  if (network.disabled) return <p role="status">此 WiFi 已停用. 启用后可检查无线连接和网络服务.</p>;
  const rows = checks.map(check => ({ ...check, ...states[check.status], title: title(check, radios) }));
  const result = summary(checks);
  const report = ["WiFi 健康检查 · " + network.ssid, result,
    ...rows.map(row => row.title + " [" + row.text + "] " + row.detail)].join("\n");
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <strong role="status" className={checks.some(item => item.status === "fail") ? "text-danger" : "text-foreground"}>
          {result}
        </strong>
        <CopyButton text={report} label="复制结果" />
      </div>
      <ul className="divide-y divide-separator">
        {rows.map(row => (
          <li key={row.key === "radio" ? "radio-" + row.radio : row.key} className="py-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-foreground font-medium">{row.title}</span>
              <Chip size="sm" variant="soft" color={row.color}>{row.text}</Chip>
            </div>
            <p className="mt-1">{row.detail}</p>
          </li>
        ))}
      </ul>
      <p className="rounded-xl bg-background p-3">
        以上为路由器端的检查结果. 请用设备连接此 WiFi,
        {network.gateway && <> 确认网关为 <span className="tabular-nums">{network.gateway}</span>,</>}
        {network.internet ? " 再打开网页验证上网情况." : " 再验证可访问的本地服务."}
      </p>
    </>
  );
}

export function WiFiHealthDialog({ api, network, radios, onClose, onChange }: Props) {
  const [checks, setChecks] = useState<WiFiCheck[]>();
  const [error, setError] = useState<{ text: string; stale: boolean }>();
  const [attempt, setAttempt] = useState(0);
  const busy = !checks && !error;

  // 一次打开或手动重试对应一次请求. 关闭时取消检查, 避免旧结果覆盖下一个热点.
  useEffect(() => {
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)]);
    api.checkWiFiHealth(network, signal).then(result => {
      if (controller.signal.aborted) return;
      if (result === null) return onChange(null);
      setChecks(result);
    }).catch(cause => {
      if (controller.signal.aborted) return;
      setError({ text: message(cause), stale: cause instanceof SessionError && cause.status === 409 });
    });
    return () => controller.abort();
  }, [api, network, attempt, onChange]);

  function retry() {
    if (busy || error?.stale) return;
    setChecks(undefined);
    setError(undefined);
    setAttempt(n => n + 1);
  }
  const close = () => onClose(!!error?.stale);
  return (
    <Modal.Backdrop isOpen onOpenChange={open => { if (!open) close(); }}>
      <Modal.Container placement="center" size="lg" scroll="inside">
        <Modal.Dialog>
          <Modal.Header>
            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
              <Modal.Heading>WiFi 健康检查</Modal.Heading>
              <bdi className="text-sm text-muted whitespace-pre-wrap wrap-anywhere">{network.ssid}</bdi>
            </div>
          </Modal.Header>
          <Modal.Body className="wrap-anywhere">
            {busy && <p className="flex items-center gap-2 py-4" role="status">
              <Spinner size="sm" aria-hidden />正在检查路由器上的 WiFi 服务...
            </p>}
            {error && <p className="text-danger" role="alert">{error.text}</p>}
            {checks && <HealthReport network={network} radios={radios} checks={checks} />}
          </Modal.Body>
          <Modal.Footer>
            {error?.stale ? <Button onPress={close}>重新加载</Button> : (
              <>
                <Button variant="secondary" onPress={close}>关闭</Button>
                {(!network.disabled || error) && <Button isDisabled={busy} onPress={retry}>重新检查</Button>}
              </>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
