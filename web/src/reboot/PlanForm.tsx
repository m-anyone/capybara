import { Button, Card, Form, Input, Label, Switch, ToggleButton } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { validPlan, type RebootPlan, type SavedPlan } from "../api/reboot";
import { message } from "../api/session";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { planAction, samePlan, weekdays } from "./plan";

interface Props {
  saved: SavedPlan;
  onSave: (plan: RebootPlan) => Promise<void>;
}

export function PlanForm({ saved, onSave }: Props) {
  const [plan, setPlan] = useState<RebootPlan>(saved);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);
  const changed = !samePlan(saved, plan);
  const action = planAction(saved, plan);

  function edit(fields: Partial<RebootPlan>) {
    setPlan({ ...plan, ...fields });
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
      await onSave(plan);
      setSuccess(true);
    } catch (cause) {
      setError(message(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card className="plan-form">
      <Form onSubmit={submit}>
        <Card.Header>
          <div>
            <Card.Title>定时重启</Card.Title>
            <Card.Description>重启期间网络会短暂中断.</Card.Description>
          </div>
          <Switch aria-label="启用定时重启" isSelected={plan.enabled} isDisabled={busy}
            onChange={enabled => edit({ enabled })}>
            <Switch.Content><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
          </Switch>
        </Card.Header>
        <div className="plan-time">
          <label htmlFor="reboot-time">重启时间</label>
          <Input id="reboot-time" name="time" type="time" step={60} required value={plan.time}
            disabled={busy} onChange={e => edit({ time: e.target.value })} />
        </div>
        <div className="plan-days">
          <div>
            <Label>重复日期</Label>
            <Button type="button" variant="ghost" size="sm" isDisabled={busy || plan.days.length === 7}
              onPress={() => edit({ days: [1, 2, 3, 4, 5, 6, 7] })}>每天</Button>
          </div>
          <div className="weekdays">
            {weekdays.map((label, i) => (
              <ToggleButton key={label} isDisabled={busy}
                isSelected={plan.days.includes(i + 1)} onChange={() => toggle(i + 1)}>
                {label}
              </ToggleButton>
            ))}
          </div>
          {plan.days.length === 0 && <p className="text-danger">请至少选择一天</p>}
        </div>
        <Card.Footer>
          {error && <span className="text-danger">{error}</span>}
          {changed && !error && <span className="text-muted">待保存</span>}
          {success && !saved.cronIssue && <span className="text-accent">已保存</span>}
          {(changed || !saved.cronIssue) &&
            <Button type="button" variant="secondary" isDisabled={!changed || busy} onPress={() => edit(saved)}>还原</Button>}
          <ServiceSetupButton type="submit" busy={busy} action={action ?? "保存"} isDisabled={!action || !validPlan(plan)} />
        </Card.Footer>
      </Form>
    </Card>
  );
}
