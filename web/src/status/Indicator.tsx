import { Chip } from "@heroui/react";

export function Indicator({ up, children }: { up: boolean; children: string }) {
  return (
    <Chip color={up ? "success" : "default"} variant="secondary">
      <span className="size-1.5 rounded-full bg-current" />
      <Chip.Label>{children}</Chip.Label>
    </Chip>
  );
}
