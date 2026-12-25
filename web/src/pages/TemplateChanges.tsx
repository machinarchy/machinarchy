// Which lines changed between two revisions of a template. What a template runs
// is only read by those who may run it, so a reader gets no choice here.
import { useState } from "react";
import { api, type RunTemplate } from "../api";
import { CompareRevisions } from "../components/CompareRevisions";
import { useCanRun } from "../run/shared";

export function TemplateChanges({ templates }: { templates: RunTemplate[] }) {
  const canRun = useCanRun();
  const changed = templates.filter((t) => t.latestRevision > 1);
  const [id, setId] = useState("");
  const chosen = changed.find((t) => t.id === id);
  if (!canRun || changed.length === 0) return null;
  return (
    <section aria-label="Compare revisions" className="compare">
      <h2 className="heading">Compare revisions</h2>
      <label>
        Template
        <select className="field" value={id} onChange={(e) => setId(e.target.value)}>
          <option value="">Choose…</option>
          {changed.map((t) => (
            <option key={t.id} value={t.id}>
              {t.name}
            </option>
          ))}
        </select>
      </label>
      {chosen && (
        <CompareRevisions
          key={chosen.id}
          latest={chosen.latestRevision}
          queryKey={["run-template", chosen.id]}
          read={async (n) => (await api.runTemplateRevision(chosen.id, n)).spec}
        />
      )}
    </section>
  );
}
