// One parameter of a template: a list to pick from when the template names its
// values, a text box when it does not. The server checks the value either way.
import type { RunTemplateParam } from "../api";

export function ParamField({ param, value, onChange }: { param: RunTemplateParam; value: string; onChange: (value: string) => void }) {
  return (
    <label>
      {param.label || param.name}
      {param.allowed ? (
        <select className="field mono" value={value} onChange={(e) => onChange(e.target.value)}>
          {!param.default && <option value="">Choose…</option>}
          {param.allowed.map((v) => (
            <option key={v} value={v}>
              {v}
            </option>
          ))}
        </select>
      ) : (
        <input
          className="field mono"
          inputMode={param.type === "int" ? "numeric" : undefined}
          spellCheck={false}
          autoCapitalize="off"
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </label>
  );
}
