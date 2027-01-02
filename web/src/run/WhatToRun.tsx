import { useQueries, useQuery, type UseQueryResult } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type KeyboardEvent } from "react";
import { api, type RunTemplate, type RunTemplateParam, type RunTemplateRevision } from "../api";
import { Failure } from "../components/Failure";
import { useShell } from "../components/Frame";
import { Icon } from "../components/Icon";
import { Spinner } from "../components/Spinner";
import { ago } from "../status";
import { SAFE_COMMANDS, usedLately } from "./command";
import { ParamField } from "./ParamField";
import { useAsking } from "./asking";
import { useCanRun } from "./shared";

/** A template as it was picked. A revision published later changes nothing here. */
export interface Picked {
  id: string;
  name: string;
  revision: number;
  description?: string;
}
export const pin = (t: RunTemplate): Picked => ({ id: t.id, name: t.name, revision: t.latestRevision, description: t.description });

export const revisionQuery = (id: string, revision: number) => ({
  queryKey: ["run-template", id, revision],
  queryFn: () => api.runTemplateRevision(id, revision),
  staleTime: Infinity,
});
export const paramsOf = (revision?: RunTemplateRevision): RunTemplateParam[] => (revision?.spec.args ?? []).flatMap((a) => (a.param ? [a.param] : []));

interface Option {
  key: string;
  icon: "templates" | "eye" | "schedules";
  name: string;
  mono: boolean;
  more?: string;
  choose: () => void;
}

/** So many templates at once; the rest is found by name. */
const SHOWN = 8;

/** One box: a command as typed, or a template found by its name. */
export function WhatToRun({
  text,
  onText,
  template,
  onTemplate,
  loading,
  templates,
  revision,
  values,
  onValue,
  list,
  onList,
}: {
  text: string;
  onText: (text: string) => void;
  template?: Picked;
  onTemplate: (template: Picked | undefined) => void;
  /** The window was opened on a template that is still looked up. */
  loading: boolean;
  templates: UseQueryResult<RunTemplate[]>;
  revision: UseQueryResult<RunTemplateRevision>;
  values: Record<string, string>;
  onValue: (name: string, value: string) => void;
  /** Whether the list under the box is open. */
  list: boolean;
  onList: (open: boolean) => void;
}) {
  const id = useId();
  const canRun = useCanRun();
  // Whoever only asks may ask for a command, never for a template.
  const { canStart, onlyAsks } = useAsking();
  const { me } = useShell();
  const [active, setActive] = useState(-1);
  const section = useRef<HTMLElement>(null);
  // The box and a picked template take each other's place, and the focus goes along.
  const follow = useRef(false);
  const settled = !template || !!revision.data || !!revision.error || !canRun;
  useEffect(() => {
    if (!follow.current || !settled) return;
    follow.current = false;
    (section.current?.querySelector<HTMLElement>("input,select") ?? section.current?.querySelector("button"))?.focus();
  }, [template, settled]);

  const typed = text.trim().toLowerCase();
  const fits = (words = "") => words.toLowerCase().includes(typed);
  const found = (onlyAsks ? [] : (templates.data ?? [])).filter((t) => fits(t.name) || fits(t.description));
  const shown = found.slice(0, SHOWN);
  const open = list && !template && !loading;
  // Only those who may run may read what a template asks for.
  const revisions = useQueries({ queries: shown.map((t) => ({ ...revisionQuery(t.id, t.latestRevision), enabled: open && canRun })) });
  const asksFor = (i: number) => {
    const params = paramsOf(revisions[i]?.data);
    return params.length > 0 ? `asks for: ${params.map((p) => (p.label || p.name).toLowerCase()).join(", ")}` : shown[i].description;
  };

  // Among the newest runs of the workspace; without an answer there is no list.
  const runs = useQuery({ queryKey: ["used-lately"], queryFn: () => api.runs(""), enabled: canStart });
  const lately = usedLately(runs.data?.items ?? [], me.id);

  const pick = (t: RunTemplate) => {
    follow.current = true;
    onTemplate(pin(t));
    onList(false);
  };
  const use = (command: string) => {
    onText(command);
    onList(false);
  };
  const clear = () => {
    follow.current = true;
    onText("");
    onTemplate(undefined);
    onList(true);
    setActive(-1);
    if (!template) section.current?.querySelector("input")?.focus();
  };

  // What is typed in full needs no offer.
  const offered = (command: string) => fits(command) && command !== text.trim();
  const groups: { head: string; items: Option[] }[] = [
    {
      head: "You used lately",
      items: lately.filter((r) => offered(r.command)).map((r) => ({ key: r.command, icon: "schedules" as const, name: r.command, mono: true, more: ago(r.at), choose: () => use(r.command) })),
    },
    { head: "Templates of your team", items: shown.map((t, i) => ({ key: t.id, icon: "templates" as const, name: t.name, mono: false, more: asksFor(i), choose: () => pick(t) })) },
    {
      head: "Only look, change nothing",
      items: SAFE_COMMANDS.filter((s) => offered(s.command) && !lately.some((r) => r.command === s.command)).map((s) => ({ key: s.command, icon: "eye" as const, name: s.command, mono: true, more: s.shows, choose: () => use(s.command) })),
    },
  ].filter((g) => g.items.length > 0);
  const options = groups.flatMap((g) => g.items);
  const listed = open && options.length > 0;
  const option = (index: number) => `${id}-${index}`;

  const onKey = (e: KeyboardEvent) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!listed) return onList(true);
      const next = active + (e.key === "ArrowDown" ? 1 : -1);
      const at = next < -1 ? options.length - 1 : next >= options.length ? -1 : next;
      setActive(at);
      document.getElementById(option(at))?.scrollIntoView?.({ block: "nearest" });
    }
    if (!listed) return;
    if (e.key === "Enter") {
      // The first Enter is about the list; a run is started by the next one.
      e.preventDefault();
      if (options[active]) options[active].choose();
      else onList(false);
    }
    if (e.key === "Escape") {
      e.stopPropagation();
      onList(false);
    }
  };

  return (
    <section ref={section} className="run-part" aria-label="What to run">
      <h3>What</h3>
      {loading ? (
        <Spinner size="sm" label="Loading the template…" />
      ) : template ? (
        <>
          <div className="run-box">
            <span className="run-box-template">
              <Icon name="templates" size={18} />
            </span>
            <p className="run-box-name">
              <strong>{template.name}</strong> <span className="small muted">template, revision {template.revision}</span>
            </p>
            <button type="button" className="icon-button" aria-label="Choose something else" onClick={clear}>
              <Icon name="close" />
            </button>
          </div>
          {template.description && <p className="small muted">{template.description}</p>}
          {!canRun ? null : revision.error ? (
            <Failure title="Couldn't load the template" error={revision.error} onRetry={() => void revision.refetch()} />
          ) : !revision.data ? (
            <Spinner size="sm" label="Loading the template…" />
          ) : (
            paramsOf(revision.data).map((p) => <ParamField key={p.name} param={p} value={values[p.name] ?? p.default ?? ""} onChange={(value) => onValue(p.name, value)} />)
          )}
        </>
      ) : (
        <div className="run-box">
          <Icon name="prompt" size={18} />
          <input
            data-autofocus
            className="mono"
            role="combobox"
            aria-label={onlyAsks ? "Command" : "Command or template"}
            aria-expanded={listed}
            aria-controls={`${id}-list`}
            aria-autocomplete="list"
            aria-activedescendant={listed && active >= 0 ? option(active) : undefined}
            placeholder={onlyAsks ? "Type a command" : "Type a command, or find a template"}
            spellCheck={false}
            autoCapitalize="off"
            autoComplete="off"
            value={text}
            onClick={() => onList(true)}
            onKeyDown={onKey}
            onChange={(e) => {
              onText(e.target.value);
              onList(true);
              setActive(-1);
            }}
          />
          {text && (
            <button type="button" className="icon-button" aria-label="Clear the command" onClick={clear}>
              <Icon name="close" />
            </button>
          )}
        </div>
      )}
      {listed && (
        <div className="run-list" id={`${id}-list`} role="listbox" aria-label="Commands and templates">
          {groups.map((group) => (
            <div key={group.head} role="group" aria-label={group.head}>
              <p className="run-list-head" aria-hidden="true">
                {group.head}
              </p>
              {group.items.map((item) => {
                const index = options.indexOf(item);
                return (
                  // The focus stays in the box; the arrow keys walk through these.
                  <div
                    key={item.key}
                    id={option(index)}
                    role="option"
                    aria-selected={index === active}
                    className="run-option"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={item.choose}
                  >
                    <Icon name={item.icon} />
                    <span className={item.mono ? "mono" : undefined}>{item.name}</span> <span className="run-option-more">{item.more}</span>
                  </div>
                );
              })}
            </div>
          ))}
        </div>
      )}
      {open && found.length > SHOWN && <p className="small muted">{found.length - SHOWN} more templates. Type a part of the name to find them.</p>}
      {open && !onlyAsks && templates.error && (
        <p className="small attention-text">
          Couldn't load the templates: {templates.error.message}.{" "}
          <button type="button" className="run-change" onClick={() => void templates.refetch()}>
            Try again
          </button>
        </p>
      )}
    </section>
  );
}
