import { Button, Spinner } from "@heroui/react";
import { useState } from "react";
import { checkPlan, loadPlan, PlanCheckError, savePlan, type RebootPlan } from "../api/reboot";
import { useSetting } from "../hooks/useSetting";
import { PowerHistory } from "./PowerHistory";
import { PlanForm } from "./PlanForm";
import { PlanSummary } from "./PlanSummary";

export function RebootPage({ onChange }: { onChange: (session: null) => void }) {
  const { saved, error, retry, apply } = useSetting(loadPlan, onChange);
  const [needsCheck, setNeedsCheck] = useState(false);

  async function submit(plan: RebootPlan, expected: RebootPlan) {
    try {
      const result = await (needsCheck ? checkPlan(plan) : savePlan(plan, expected));
      setNeedsCheck(false);
      apply(result);
    } catch (cause) {
      if (cause instanceof PlanCheckError) {
        // 无法读取系统状态时暂时隐藏旧预览, 下一次点击只重新核对.
        setNeedsCheck(!cause.actual);
        if (cause.actual) apply(cause.actual);
      }
      throw cause;
    }
  }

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
      <PlanForm saved={saved} needsCheck={needsCheck} onSave={submit} />
      {!needsCheck && <PlanSummary plan={saved} />}
      <PowerHistory onChange={onChange} routerTime={saved.routerTime} />
    </div>
  );
}
