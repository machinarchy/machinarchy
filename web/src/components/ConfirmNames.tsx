import { Icon } from "./Icon";

/** Asks for the name of each protected environment. The server checks them again. */
export function ConfirmNames({ names, verb, typed, onType }: { names: string[]; verb: string; typed: Record<string, string>; onType: (typed: Record<string, string>) => void }) {
  return names.map((name) => (
    <label key={name} className="confirm">
      <span>
        This touches <Icon name="lock" size={12} /> <strong>{name}</strong>, a protected environment. Type its name to {verb}.
      </span>
      <input className="field" autoComplete="off" autoCapitalize="off" spellCheck={false} value={typed[name] ?? ""} onChange={(e) => onType({ ...typed, [name]: e.target.value })} />
    </label>
  ));
}

export const allTyped = (names: string[], typed: Record<string, string>) => names.every((name) => typed[name]?.trim() === name);
