import { Label, ToggleButton } from "@heroui/react";
import type { WiFiInput, WiFiRadio } from "../api/wifi";
import { bandIDs, toggleBand } from "./bands";
import { radioName } from "./labels";

interface Props {
  radios: WiFiRadio[];
  value: Pick<WiFiInput, "radio" | "secondary">;
  busy: boolean;
  enabled: boolean;
  onChange: (value: Props["value"]) => void;
}

export function BandPicker({ radios, value, busy, enabled, onChange }: Props) {
  const selected = bandIDs(value);
  const enabling = enabled && radios.some(r => r.disabled && selected.includes(r.id));
  return (
    <div className="wifi-picker">
      <div className="flex items-center justify-between gap-2">
        <Label>频段</Label>
        {selected.length === 2 && <span className="text-xs text-accent">双频合一</span>}
      </div>
      <div className="wifi-band-options">
        {radios.map(r => (
          <ToggleButton key={r.id} isDisabled={busy} isSelected={selected.includes(r.id)}
            onChange={() => onChange(toggleBand(radios, value, r))}>
            {radioName(r, radios)}
          </ToggleButton>
        ))}
      </div>
      {enabling && <p className="text-sm text-muted">应用时将启用所选的无线设备.</p>}
    </div>
  );
}
