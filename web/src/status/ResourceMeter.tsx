import { Meter } from "@heroui/react";

interface Props {
  label: string;
  usage?: { used: number; total: number };
  format: (bytes: number) => string;
}

export function ResourceMeter({ label, usage, format }: Props) {
  if (!usage || !(usage.total > 0 && usage.used >= 0 && usage.used <= usage.total)) {
    return <div className="resource-heading"><span>{label}</span><span>暂不可用</span></div>;
  }

  return (
    <Meter value={usage.used} maxValue={usage.total} aria-label={label}>
      <div className="resource-heading">
        <span>{label} <Meter.Output /></span>
        <span>{format(usage.used)} / {format(usage.total)}</span>
      </div>
      <Meter.Track><Meter.Fill /></Meter.Track>
    </Meter>
  );
}
