import { Pencil } from "lucide-react";
import { useId, useState } from "react";
import type { RunnerName } from "../../api/types";
import { useRunnerNames } from "../../hooks/useRunnerNames";
import { Overlay } from "../common/Overlay";
import { RunnerNameRow } from "./RunnerNameRow";

/**
 * Runner names: each worker gets a name from its family's pool the first time
 * it claims work, and keeps it. The section lists them compactly, by family;
 * Edit names opens a dialog with one rename row per runner.
 */
export function RunnerNamesSection() {
  const id = useId();
  const { directory, refresh } = useRunnerNames();
  const [isEditing, setEditing] = useState(false);
  const runners = [...directory.values()];
  const families = byFamily(runners);
  return (
    <section className="settings-section" aria-labelledby={`${id}-title`}>
      <div className="settings-section__head">
        <h2 id={`${id}-title`} className="settings-section__title">Runner names</h2>
        {runners.length > 0 && (
          <button type="button" className="button button--secondary button--small" onClick={() => setEditing(true)}>
            <Pencil size={14} aria-hidden="true" />
            Edit names
          </button>
        )}
      </div>
      <p className="muted small">
        Each runner takes a name from its family&apos;s pool the first time it claims work, and keeps it across restarts.
      </p>
      {runners.length === 0 && <p className="muted small" role="status">No runner has claimed work yet.</p>}
      {families.map(([family, members]) => (
        <div key={family} className="runner-names__family">
          <span className="runner-names__family-label">{family}</span>
          <ul className="runner-names__list">
            {members.map((runner) => (
              <li key={runner.worker} className="runner-names__chip" title={runner.worker}>
                {runner.display_name}
                <span className="runner-names__worker">{runner.worker}</span>
              </li>
            ))}
          </ul>
        </div>
      ))}
      {isEditing && (
        <Overlay variant="dialog" label="Edit runner names" onClose={() => setEditing(false)}>
          <div className="sheet">
            <header className="sheet__header">
              <h2 className="sheet__title">Edit runner names</h2>
            </header>
            <div className="sheet__body runner-names__editor">
              {families.map(([family, members]) => (
                <div key={family}>
                  <h3 className="runner-names__family-label">{family}</h3>
                  {members.map((runner) => <RunnerNameRow key={runner.worker} runner={runner} onRenamed={refresh} />)}
                </div>
              ))}
            </div>
            <footer className="sheet__footer">
              <button type="button" className="button button--primary" onClick={() => setEditing(false)}>Done</button>
            </footer>
          </div>
        </Overlay>
      )}
    </section>
  );
}

/** Runners grouped by family, families and runners in worker-id order. */
function byFamily(runners: RunnerName[]): [string, RunnerName[]][] {
  const groups = new Map<string, RunnerName[]>();
  for (const runner of [...runners].sort((a, b) => a.worker.localeCompare(b.worker, undefined, { numeric: true }))) {
    groups.set(runner.family, [...(groups.get(runner.family) ?? []), runner]);
  }
  return [...groups.entries()].sort(([a], [b]) => a.localeCompare(b));
}
