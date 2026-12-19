import { Button, Chip, Label, Switch, Tooltip } from "@heroui/react";
import { canEditWiFiPassword, type WiFiNetwork, type WiFiRadio } from "../api/wifi";
import { Icon } from "../components/Icon";
import { permissions } from "./access";
import { isDualBandRadio } from "./bands";
import { encryptionName } from "./labels";
import { networkRuntime, runtimeLabels } from "./runtime";
import type { WiFiAction } from "./actions";

const colors = {
  running: "success", starting: "accent", dfs: "warning", failed: "danger", disabled: "default", unknown: "default",
} as const;

interface Props {
  network: WiFiNetwork;
  radios: WiFiRadio[];
  onAction: (action: WiFiAction) => void;
}

export function WiFiRow({ network, radios, onAction }: Props) {
  const disabled = network.disabled || radios.some(r =>
    r.disabled && (r.id === network.radio || r.id === network.secondary));
  const editLabel = canEditWiFiPassword(network.encryption) ? "编辑名称和密码" : "编辑名称";
  const canEditBands = network.canChangeBands && radios.filter(isDualBandRadio).length > 1;
  const { bands, partial, details } = networkRuntime(network, radios);
  return (
    <div className="wifi-row wifi-network">
      <div>
        <div className="wifi-identity">
          <strong className="wifi-name"><bdi>{network.ssid}</bdi></strong>
          <Tooltip delay={350}>
            <Button isIconOnly size="sm" variant="ghost" aria-label={network.ssid + " " + editLabel}
              onPress={() => onAction({ kind: "edit", network })}><Icon name="edit" /></Button>
            <Tooltip.Content>{editLabel}</Tooltip.Content>
          </Tooltip>
        </div>
        <p className="wifi-subnet">{network.gateway
          ? network.gateway.replace(/\.\d+$/, ".0/24") : network.canToggle ? "共享网段" : "自定义网络"}</p>
      </div>
      <div className="wifi-radio">
        {bands.map(band => (
          <div key={band.id} className="wifi-band">
            <span>{band.name}</span>
            <Chip size="sm" variant="soft" color={colors[band.state]}>{runtimeLabels[band.state]}</Chip>
          </div>
        ))}
        {canEditBands && (
          <Button isIconOnly size="sm" variant="ghost" aria-label={network.ssid + " 编辑频段"}
            onPress={() => onAction({ kind: "bands", network })}><Icon name="edit" /></Button>
        )}
      </div>
      <span className="wifi-clients" title={network.connected == null ? "暂时无法读取连接设备数" : undefined}>
        <Icon name="devices" />{network.connected == null ? "—" : network.connected + " 台"}
      </span>
      <span className="wifi-encryption">{encryptionName(network.encryption)}</span>
      <div className="wifi-state">
        <Switch aria-label={network.ssid + " 启用"} isSelected={!disabled}
          onChange={enabled => onAction({ kind: "power", network, enabled })}>
          <Switch.Content>
            <Label>{disabled ? "已停用" : "已启用"}</Label>
            <Switch.Control><Switch.Thumb /></Switch.Control>
          </Switch.Content>
        </Switch>
      </div>
      {network.canToggle && network.gateway ? (
        <div className="wifi-permissions">
          {permissions.map(({ key: kind, label }) => (
            <div className="wifi-access" key={kind}>
              <Switch aria-label={network.ssid + " " + label} isSelected={!!network[kind]}
                onChange={() => onAction({ kind, network })}>
                <Switch.Content>
                  <Label>{label}</Label>
                  <Switch.Control><Switch.Thumb /></Switch.Control>
                </Switch.Content>
              </Switch>
            </div>
          ))}
        </div>
      ) : (
        <div className="wifi-existing">
          {network.canToggle ? (
            <Button variant="secondary" size="sm" onPress={() => onAction({ kind: "isolate", network })}>启用独立网段</Button>
          ) : <span className="text-muted">由系统管理</span>}
        </div>
      )}
      <Button variant="ghost" size="sm" className="wifi-delete text-danger"
        onPress={() => onAction({ kind: "delete", network })}>删除</Button>
      {(partial || details.length > 0) && (
        <div className="wifi-runtime-detail">
          {partial && <Chip size="sm" color="warning" variant="soft">部分异常</Chip>}
          {details.map(detail => <span key={detail}>{detail}</span>)}
        </div>
      )}
    </div>
  );
}
