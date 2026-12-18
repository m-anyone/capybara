import { ComboBox, Input, ListBox } from "@heroui/react";
import { useMemo } from "react";

interface Props {
  zones: string[];
  value: string;
  busy: boolean;
  onChange: (value: string) => void;
}

export function TimezonePicker({ zones, value, busy, onChange }: Props) {
  const items = useMemo(() => zones.map(id => ({ id })), [zones]);
  return (
    <ComboBox aria-label="系统时区" fullWidth autoFocus menuTrigger="input"
      defaultItems={items} isDisabled={busy} inputValue={value} onInputChange={onChange}
      allowsEmptyCollection allowsCustomValue>
      <ComboBox.InputGroup>
        <Input placeholder="搜索时区, 例如 Asia/Shanghai" spellCheck="false" autoCapitalize="none"
          onFocus={event => event.currentTarget.select()} />
        <ComboBox.Trigger />
      </ComboBox.InputGroup>
      <ComboBox.Popover className="zone-popover">
        <ListBox renderEmptyState={() => <p className="p-3 text-muted">没有匹配的时区</p>}>
          {({ id }: { id: string }) => <ListBox.Item id={id} textValue={id}>{id}</ListBox.Item>}
        </ListBox>
      </ComboBox.Popover>
    </ComboBox>
  );
}
