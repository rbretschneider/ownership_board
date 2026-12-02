import { useEffect, useId, useState } from "react";
import { useApi } from "../../api/ApiContext";
import type { BoardSettings, ManagerStatus } from "../../api/types";
import { ErrorState } from "../common/ErrorState";
import { LoadingState } from "../common/LoadingState";
import { useToast } from "../toast/ToastContext";

type ManagerSettings = Pick<BoardSettings,
  "manager_enabled" | "manager_build_cap" | "manager_stall_minutes" | "manager_daily_budget_usd" | "manager_budget_off">;

/**
 * The board manager: an agent that keeps autonomous tickets moving at the
 * lowest token cost. It answers their questions, clears blockers and stops
 * cycles. Its decisions appear on each ticket's timeline.
 */
export function ManagerSection() {
  const api = useApi();
  const toast = useToast();
  const id = useId();
  const [settings, setSettings] = useState<ManagerSettings | null>(null);
  const [status, setStatus] = useState<ManagerStatus | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let active = true;
    Promise.all([api.settings(), api.managerStatus()]).then(
      ([s, st]) => {
        if (!active) return;
        setSettings(pick(s));
        setStatus(st);
      },
      (cause) => { if (active) setError(String(cause)); },
    );
    return () => { active = false; };
  }, [api]);

  const save = async (patch: Partial<ManagerSettings>) => {
    if (!settings) return;
    const before = settings;
    setSettings({ ...settings, ...patch });
    setBusy(true);
    try {
      setSettings(pick(await api.editSettings(patch)));
    } catch (cause) {
      setSettings(before);
      toast.error(`Couldn't save manager settings: ${cause instanceof Error ? cause.message : String(cause)}`);
    } finally {
      setBusy(false);
    }
  };

  const numberField = (key: keyof Omit<ManagerSettings, "manager_enabled" | "manager_budget_off">, label: string, hint: string, min: number, max: number) =>
    settings && (
      <div className="field">
        <label className="field__label" htmlFor={`${id}-${key}`}>{label}</label>
        <input className="input" id={`${id}-${key}`} type="number" min={min} max={max} defaultValue={settings[key]}
          disabled={busy} aria-describedby={`${id}-${key}-hint`}
          onBlur={(e) => {
            const value = Number(e.target.value);
            if (Number.isInteger(value) && value !== settings[key]) void save({ [key]: value } as Partial<ManagerSettings>);
          }} />
        <p className="field__hint" id={`${id}-${key}-hint`}>{hint}</p>
      </div>
    );

  return (
    <section className="settings-section" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className="settings-section__title">Board manager</h2>
      {error && <ErrorState message={error} onRetry={() => window.location.reload()} />}
      {!settings && !error && <LoadingState label="Loading manager settings" />}
      {settings && (
        <>
          <div className="field">
            <label className="switch" htmlFor={`${id}-enabled`}>
              <input id={`${id}-enabled`} type="checkbox" role="switch" className="switch__input" checked={settings.manager_enabled}
                disabled={busy} onChange={(e) => void save({ manager_enabled: e.target.checked })} />
              <span className="switch__track" aria-hidden="true" />
              <span className="switch__label">Manager on</span>
            </label>
            <p className="muted small">
              Wakes only for incidents nobody else owns: a blocked or stalled autonomous ticket, a red default branch, a
              stuck CI queue or an offline runner. It tries each incident at most twice, then pages you. A ticket that keeps
              failing the same way is its own worker's job: the worker asks an independent advisor model for a diagnosis,
              takes the recommendation, and after six failed verifications splits the ticket. Product-level answers are
              logged on the ticket so you can override them. Run it with a token created as Board manager.
            </p>
          </div>
          {numberField("manager_build_cap", "Build cap", "Flag a ticket once it has more build passes than this.", 1, 50)}
          {numberField("manager_stall_minutes", "Stall after (minutes)", "Flag a ticket nobody has touched for this long.", 15, 2880)}
          <div className="field">
            <label className="switch" htmlFor={`${id}-budget-off`}>
              <input id={`${id}-budget-off`} type="checkbox" role="switch" className="switch__input" checked={!settings.manager_budget_off}
                disabled={busy} onChange={(e) => void save({ manager_budget_off: !e.target.checked })} />
              <span className="switch__track" aria-hidden="true" />
              <span className="switch__label">Daily budget</span>
            </label>
            <p className="muted small">
              Off: the manager always runs its sessions, with no daily cap. Spend is still counted below. On: once the day's
              budget is spent, each new incident pages you instead of waiting silently for tomorrow.
            </p>
          </div>
          {!settings.manager_budget_off &&
            numberField("manager_daily_budget_usd", "Daily budget (USD)", "Model spend allowed per UTC day. 0 means flags only, no model sessions.", 0, 500)}
          {status && (
            <p className="muted small">
              {settings.manager_budget_off
                ? `Today: $${status.today.cost_usd.toFixed(2)} in ${status.today.sessions} session(s); no daily cap.`
                : `Today: $${status.today.cost_usd.toFixed(2)} in ${status.today.sessions} session(s); $${Math.max(0, status.remaining_usd).toFixed(2)} left.`}
            </p>
          )}
          <p className="muted small">
            Open incidents and the session history are on the <a href="#/team">Team</a> page: select the board manager.
          </p>
        </>
      )}
    </section>
  );
}

function pick(s: BoardSettings): ManagerSettings {
  return {
    manager_enabled: s.manager_enabled,
    manager_build_cap: s.manager_build_cap,
    manager_stall_minutes: s.manager_stall_minutes,
    manager_daily_budget_usd: s.manager_daily_budget_usd,
    manager_budget_off: s.manager_budget_off,
  };
}
