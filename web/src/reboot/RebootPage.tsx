import { Button, Spinner } from "@heroui/react";
import { loadPlan, savePlan } from "../api/reboot";
import { useSetting } from "../hooks/useSetting";
import { PowerHistory } from "./PowerHistory";
import { PlanForm } from "./PlanForm";
import { PlanSummary } from "./PlanSummary";

export function RebootPage({ onChange }: { onChange: (session: null) => void }) {
  const { saved, error, retry, apply } = useSetting(loadPlan, onChange);

  if (error) return (
    <div className="plan-layout">
      <div className="col-span-full flex flex-wrap items-center gap-3">
        <span className="text-danger wrap-anywhere">{error}</span>
        <Button variant="secondary" onPress={retry}>重新加载</Button>
      </div>
      <PowerHistory onChange={onChange} />
    </div>
  );
  if (!saved) return <Spinner className="mx-auto my-10" />;

  return (
    <div className="plan-layout">
      <PlanForm saved={saved} onSave={async plan => apply(await savePlan(plan))} />
      <PlanSummary plan={saved} />
      <PowerHistory onChange={onChange} routerTime={saved.routerTime} />
    </div>
  );
}
