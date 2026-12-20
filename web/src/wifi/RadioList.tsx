import { Button, Card, Chip } from "@heroui/react";
import type { WiFiRadio } from "../api/wifi";
import { Icon } from "../components/Icon";
import { radioName } from "./labels";
import { canEditRadio, channelLabel, type EditableRadio, powerLabel, splitMode } from "./radioOptions";

interface Props {
  radios: WiFiRadio[];
  onEdit: (radio: EditableRadio) => void;
}

const fields = ["无线模式", "信道", "信道宽度", "最大发射功率"];

function values(radio: WiFiRadio) {
  const s = radio.settings;
  const mode = s && splitMode(s.htmode);
  return [
    { value: mode?.label },
    { value: s && channelLabel(s.channel), current: s?.currentChannel },
    { value: mode?.widthLabel, current: s?.currentWidth, unit: " MHz" },
    { value: s && powerLabel(s.txpower), current: s?.currentPower, unit: " dBm" },
  ];
}

export function RadioList({ radios, onEdit }: Props) {
  return (
    <Card className="wifi-list">
      <Card.Header>
        <Card.Title>无线网卡 <Chip size="sm" variant="secondary">{radios.length}</Chip></Card.Title>
      </Card.Header>
      {radios.length ? (
        <div>
          <div className="radio-row radio-head">
            <span>频段 / 网卡</span>
            {fields.map(label => <span key={label}>{label}</span>)}
            <span>状态</span><span>操作</span>
          </div>
          {radios.map(radio => (
            <div key={radio.id} className="radio-row radio-device">
              <div className="radio-identity">
                <Icon name="wifi" />
                <div><strong>{radioName(radio, [])}</strong>{radio.band && <small>{radio.id}</small>}</div>
              </div>
              {values(radio).map(({ value, current, unit }, index) => (
                <div key={fields[index]} className="radio-value">
                  <span>{fields[index]}</span>
                  {value ?? "—"}
                  {current != null && <small>当前 {current}{unit}</small>}
                </div>
              ))}
              <Chip size="sm" variant="soft" color={radio.disabled ? "default" : "success"}>
                {radio.disabled ? "已停用" : "已启用"}
              </Chip>
              {canEditRadio(radio) ? (
                <Button size="sm" variant="secondary" aria-label={radio.id + " 编辑网卡"} onPress={() => onEdit(radio)}>
                  <Icon name="edit" />编辑
                </Button>
              ) : <span className="text-muted" title="暂未获取可调整的网卡参数">只读</span>}
            </div>
          ))}
        </div>
      ) : <div className="wifi-empty"><Icon name="wifi" />未检测到无线设备</div>}
    </Card>
  );
}
