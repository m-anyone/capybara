import { Button, Card, Form, Input, Label, Switch, ToggleButton } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { PlanCheckError, validPlan, type RebootPlan, type SavedPlan } from "../api/reboot";
import { message } from "../api/session";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { planAction, samePlan, weekdays } from "./plan";
import { PlanConflict } from "./PlanConflict";

interface Props {
  saved: SavedPlan;
  needsCheck: boolean;
  onSave: (plan: RebootPlan, expected: RebootPlan) => Promise<void>;
}

export function PlanForm({ saved, needsCheck, onSave }: Props) {
  const [plan, setPlan] = useState<RebootPlan>(saved);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);
  const [review, setReview] = useState("");
  const changed = !samePlan(saved, plan);
  const locked = busy || needsCheck;
  const action = needsCheck ? "重新核对" : planAction(saved, plan, !!review);

  function edit(fields: Partial<RebootPlan>) {
    const draft = { ...plan, ...fields };
    setPlan(draft);
    if (samePlan(saved, draft)) setReview("");
    setSuccess(false);
    setError("");
  }

  function toggle(day: number) {
    const days = plan.days.includes(day) ? plan.days.filter(d => d !== day) : [...plan.days, day];
    edit({ days: days.sort((a, b) => a - b) });
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !action || !validPlan(plan)) return;
    setBusy(true);
    setSuccess(false);
    setError("");
    try {
      await onSave(plan, saved);
      setReview("");
      setSuccess(true);
    } catch (cause) {
      // 父页面更新已保存的计划, 表单保留草稿. 由用户核对后再次提交或还原.
      if (cause instanceof PlanCheckError && cause.actual && !samePlan(cause.actual, plan)) {
        setReview(cause.message);
      } else {
        if (cause instanceof PlanCheckError) setReview("");
        setError(cause instanceof PlanCheckError ? cause.message : message(cause));
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card className={needsCheck ? "plan-form col-span-full" : "plan-form"}>
      <Form onSubmit={submit}>
        <Card.Header>
          <div>
            <Card.Title>定时重启</Card.Title>
            <Card.Description>重启期间网络会短暂中断.</Card.Description>
          </div>
          <Switch aria-label="启用定时重启" isSelected={plan.enabled} isDisabled={locked}
            onChange={enabled => edit({ enabled })}>
            <Switch.Content><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
          </Switch>
        </Card.Header>
        <div className="plan-time">
          <label htmlFor="reboot-time">重启时间</label>
          <Input id="reboot-time" name="time" type="time" step={60} required value={plan.time}
            disabled={locked} onChange={e => edit({ time: e.target.value })} />
        </div>
        <div className="plan-days">
          <div>
            <Label>重复日期</Label>
            <Button type="button" variant="ghost" size="sm" isDisabled={locked || plan.days.length === 7}
              onPress={() => edit({ days: [1, 2, 3, 4, 5, 6, 7] })}>每天</Button>
          </div>
          <div className="weekdays">
            {weekdays.map((label, i) => (
              <ToggleButton key={label} isDisabled={locked}
                isSelected={plan.days.includes(i + 1)} onChange={() => toggle(i + 1)}>
                {label}
              </ToggleButton>
            ))}
          </div>
          {plan.days.length === 0 && <p className="text-danger">请至少选择一天</p>}
        </div>
        {review && <PlanConflict title={review} saved={saved} />}
        <Card.Footer>
          {error && <span className="text-danger">{error}</span>}
          {changed && !busy && !error && !review && <span className="text-muted">待保存</span>}
          {success && !saved.cronIssue && <span className="text-accent">已保存</span>}
          {!needsCheck && (changed || !saved.cronIssue) &&
            <Button type="button" variant="secondary" isDisabled={!changed || busy} onPress={() => edit(saved)}>还原</Button>}
          <ServiceSetupButton type="submit" busy={busy} action={action ?? "保存"} isDisabled={!action || !validPlan(plan)} />
        </Card.Footer>
      </Form>
    </Card>
  );
}
