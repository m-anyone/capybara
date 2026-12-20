import { Button, Form, Label, ListBox, Modal, Select, Spinner } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { message, SessionError } from "../api/session";
import { wiFiRadioDfs, wiFiRadioError, type WiFiAPI, type WiFiConfig, type WiFiNetwork, type WiFiRadioInput } from "../api/wifi";
import { ConnectionWarning } from "./ConnectionWarning";
import { radioName } from "./labels";
import { affectedSSIDs, channelLabel, type EditableRadio, powerLabel, radioOptions, splitMode } from "./radioOptions";

interface Props {
  api: WiFiAPI;
  radio: EditableRadio;
  networks: WiFiNetwork[];
  onClose: (stale: boolean) => void;
  onSave: (config: WiFiConfig | null) => void;
}

interface ChoiceProps {
  label: string;
  value: string;
  options: string[];
  format: (value: string) => string;
  onChange: (value: string) => void;
  disabled: boolean;
}

function Choice({ label, value, options, format, onChange, disabled }: ChoiceProps) {
  // 空字符串是 UCI 中的默认功率值, 为其分配明确的列表键.
  const id = (item: string) => "choice:" + item;
  return (
    <Select fullWidth value={id(value)} isDisabled={disabled || options.length < 2}
      onChange={key => {
        const next = options.find(item => id(item) === key);
        if (next !== undefined) onChange(next);
      }}>
      <Label>{label}</Label>
      <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
      <Select.Popover className="radio-popover">
        <ListBox>
          {options.map(item => (
            <ListBox.Item key={id(item)} id={id(item)} textValue={format(item)}>{format(item)}</ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

export function RadioDialog({ api, radio, networks, onClose, onSave }: Props) {
  const { settings } = radio;
  const [draft, setDraft] = useState<WiFiRadioInput>(() => ({
    channel: settings.channel, htmode: settings.htmode, txpower: settings.txpower,
  }));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  const options = radioOptions(settings, draft.htmode);
  const ssids = affectedSSIDs(radio, networks);
  const invalid = wiFiRadioError(radio, draft);
  const unchanged = draft.channel === settings.channel && draft.htmode === settings.htmode && draft.txpower === settings.txpower;
  const locked = busy || stale;
  const fixedMode = locked || !settings.channels.length;

  function change(patch: Partial<WiFiRadioInput>) {
    setDraft({ ...draft, ...patch });
    setError("");
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (locked || invalid || unchanged) return;
    setBusy(true);
    setError("");
    try {
      onSave(await api.setWiFiRadio(radio, draft));
      onClose(false);
    } catch (cause) {
      // 关联热点仍在恢复或配置已变化时, 重新加载网卡和热点后再确认.
      setStale(cause instanceof SessionError && (cause.status === 409 || cause.status === 424));
      setError(message(cause));
      setBusy(false);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(stale); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog className="wifi-dialog">
          <Form onSubmit={submit}>
            <Modal.Header>
              <Modal.Heading>编辑无线网卡</Modal.Heading>
              <p className="text-sm text-muted wrap-anywhere">{radioName(radio, [])} · {radio.id}</p>
            </Modal.Header>
            <Modal.Body className="flex flex-col gap-4">
              <div className="radio-fields">
                <Choice label="无线模式" disabled={fixedMode} value={splitMode(draft.htmode).mode} options={options.modes}
                  format={value => splitMode(value).label} onChange={key => change({ htmode: options.changeMode(key) })} />
                <Choice label="信道宽度" disabled={fixedMode} value={draft.htmode} options={options.widths}
                  format={value => splitMode(value).widthLabel} onChange={htmode => change({ htmode })} />
                <Choice label="信道" disabled={locked} value={draft.channel} options={options.channels}
                  format={value => channelLabel(value) + (settings.dfs.includes(Number(value)) ? " (DFS)" : "")}
                  onChange={channel => change({ channel })} />
                <Choice label="最大发射功率" disabled={locked} value={draft.txpower} options={options.powers}
                  format={powerLabel} onChange={txpower => change({ txpower })} />
              </div>
              {wiFiRadioDfs(radio, draft) && <p className="text-sm text-muted">DFS 雷达检测可能需要几分钟.</p>}
              <div className="radio-impact">
                {ssids.length ? (
                  <>
                    <strong>受影响的 WiFi</strong>
                    <ul>{ssids.map(ssid => <li key={ssid}><bdi>{ssid}</bdi></li>)}</ul>
                  </>
                ) : <p>当前网卡尚未关联 WiFi.</p>}
              </div>
              {(invalid || error) && <p role="alert" className="text-sm text-danger">{invalid || error}</p>}
            </Modal.Body>
            <Modal.Footer>
              {!stale && !radio.disabled && ssids.length > 0 && <ConnectionWarning risk="reconnect" />}
              {stale ? <Button type="button" onPress={() => onClose(true)}>重新加载</Button> : (
                <>
                  <Button type="button" variant="secondary" isDisabled={busy} onPress={() => onClose(false)}>取消</Button>
                  <Button type="submit" isDisabled={!!invalid || unchanged} isPending={busy}>
                    {busy && <Spinner size="sm" color="current" />}确认保存
                  </Button>
                </>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
