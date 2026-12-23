import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, type KeyboardEvent } from "react";
import { Link } from "react-router";
import { api, type Environment, type Host } from "../api";
import { hostState } from "../status";
import { Icon } from "./Icon";
import { Lamp } from "./Lamp";

const count = (n: number) => (n === 0 ? "No hosts yet" : n === 1 ? "1 host" : `${n} hosts`);

// An environment's state in words. "All healthy" only when every host says so.
function Health({ hosts }: { hosts: Host[] }) {
  if (hosts.length === 0) return null;
  const states = hosts.map(hostState);
  const needy = states.filter((s) => s.needsYou).length;
  if (needy) return <Lamp state="attention" label={`${needy} ${needy === 1 ? "needs" : "need"} you`} />;
  const checking = states.filter((s) => s.lamp !== "ok").length;
  return checking ? <Lamp state="working" label={`${checking} checking`} /> : <Lamp state="ok" label="All healthy" />;
}

// The environment button in the top bar, and its menu. A protected environment
// has a lock.
export function EnvironmentPicker({
  environments,
  selected,
  open,
  onOpen,
  onSelect,
}: {
  environments: Environment[];
  selected?: Environment;
  open: boolean;
  onOpen: (open: boolean) => void;
  onSelect: (id: string) => void;
}) {
  const pill = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  // With one environment, the button names it, as the design shows.
  const only = !selected && environments.length === 1 ? environments[0] : undefined;
  const shown = selected ?? only;
  const name = shown?.name ?? "All environments";
  // The hosts of all environments, read only while the menu is open.
  const all = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts(), enabled: open });
  // An old list after a failed read must not call anything healthy.
  const hosts = all.error ? undefined : all.data;
  const close = () => {
    onOpen(false);
    pill.current?.focus();
  };
  useEffect(() => {
    if (open) menu.current?.querySelector<HTMLElement>('[aria-pressed="true"]')?.focus();
  }, [open]);

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape" && open) return close();
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    e.preventDefault();
    if (!open) return onOpen(true);
    const items = [...(menu.current?.querySelectorAll<HTMLElement>("button, a") ?? [])];
    const at = items.indexOf(document.activeElement as HTMLElement);
    const step = e.key === "ArrowDown" ? 1 : -1;
    items[at < 0 ? 0 : (at + step + items.length) % items.length]?.focus();
  };

  const option = (environment?: Environment) => {
    const id = environment ? String(environment.id) : "";
    const chosen = id === String(shown?.id ?? "");
    const own = environment ? hosts?.filter((h) => h.metadata.environmentId === environment.id) : hosts;
    return (
      <button
        key={id}
        type="button"
        className="env-item"
        aria-pressed={chosen}
        onClick={() => {
          onSelect(id);
          close();
        }}
      >
        <span className="env-check">{chosen && <Icon name="check" />}</span>
        <span className="env-words">
          <span className="env-title">
            {environment?.name ?? "All environments"}
            {environment?.protected && (
              <>
                <Icon name="lock" size={14} />
                <span className="sr-only">, protected</span>
              </>
            )}
          </span>
          {own && <span className="mx-hint">{count(own.length)}</span>}
        </span>
        {environment && own && <Health hosts={own} />}
      </button>
    );
  };

  return (
    <div className="menu-slot" onKeyDown={onKeyDown}>
      <button
        ref={pill}
        type="button"
        className="btn btn-sm env-pill"
        aria-label={`Environment: ${name}${shown?.protected ? ", protected" : ""}`}
        title={shown?.protected ? "Protected: a run or a change to a host asks for its name" : undefined}
        aria-expanded={open}
        onClick={() => onOpen(!open)}
      >
        {shown?.protected && <Icon name="lock" size={14} />}
        <span className="env-name">{name}</span>
        <Icon name="chevron" size={12} />
      </button>
      {/* On a phone the page under the panel is dimmed, and a tap there closes it. */}
      {open && <div className="env-scrim" aria-hidden="true" onClick={close} />}
      {open && (
        <div ref={menu} className="menu env-menu" role="group" aria-label="Environments">
          <span className="env-head">Show hosts from</span>
          {option()}
          {environments.map(option)}
          <div className="env-line" />
          <Link to="/settings/workspace" className="env-item" onClick={() => onOpen(false)}>
            <span className="env-check">
              <Icon name="sliders" />
            </span>
            Manage environments
          </Link>
          {shown?.protected && (
            <p className="env-note">
              <Icon name="lock" size={14} />
              <span>{shown.name} is protected: a run or a change to a host asks you to type its name.</span>
            </p>
          )}
        </div>
      )}
    </div>
  );
}
