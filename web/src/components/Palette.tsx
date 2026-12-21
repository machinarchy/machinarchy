import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useNavigate } from "react-router";
import { api, type Host } from "../api";
import { runLook, shortRun, taskName } from "../run/states";
import { hostState } from "../status";
import { Dialog } from "./Dialog";
import { Lamp } from "./Lamp";

// Only pages that exist: the sidebar hides the rest until their stage.
const pages = [
  { name: "Hosts", to: "/hosts" },
  { name: "Runs", to: "/runs" },
  { name: "Approvals", to: "/approvals" },
  { name: "Configurations", to: "/configurations" },
  { name: "Assignments", to: "/assignments" },
  { name: "Plans and applies", to: "/plans" },
  { name: "Rollouts", to: "/rollouts" },
  { name: "Policies", to: "/policies" },
  { name: "Compliance", to: "/compliance" },
  { name: "Workflows", to: "/workflows" },
  { name: "Templates", to: "/templates" },
  { name: "Schedules", to: "/schedules" },
  { name: "Groups", to: "/groups" },
  { name: "Settings", to: "/settings" },
  { name: "Settings: Server", to: "/settings/server" },
];

type Found = { name: string; to: string; kind: "Host" | "Run" | "Page"; host?: Host; id?: string; state?: string; text?: string };
const groupName = { Host: "Hosts", Run: "Runs", Page: "Pages" };

export function Palette({ hosts, onClose }: { hosts: Host[]; onClose: () => void }) {
  const navigate = useNavigate();
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const wanted = text.trim().toLowerCase();
  // The newest runs only: the Runs page has the rest. A failed read leaves hosts and pages searchable.
  const runs = useQuery({ queryKey: ["palette-runs"], queryFn: () => api.runs(""), staleTime: 10_000 });
  const found: Found[] = [
    ...hosts.map((h): Found => ({ name: h.metadata.name, to: `/hosts/${h.metadata.id}`, kind: "Host", host: h })),
    ...(runs.data?.items ?? []).map(
      (r): Found => ({ name: taskName(r.task), to: `/runs/${r.id}`, kind: "Run", id: r.id, state: r.state, text: `${taskName(r.task)} ${r.task} r-${r.id} ${r.state}` }),
    ),
    ...pages.map((p): Found => ({ ...p, kind: "Page" })),
  ]
    .filter((item) => (item.text ?? item.name).toLowerCase().includes(wanted))
    .slice(0, 12);
  const go = (to: string) => {
    onClose();
    navigate(to);
  };

  return (
    <Dialog label="Search or jump to" className="palette" onClose={onClose}>
      <input
        data-autofocus
        className="field"
        aria-label="Search hosts and pages"
        placeholder="Search or jump to…"
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          setAt(0);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            setAt((i) => (i + (e.key === "ArrowDown" ? 1 : found.length - 1)) % Math.max(found.length, 1));
          }
          if (e.key === "Enter" && found[at]) go(found[at].to);
        }}
      />
      <ul className="palette-list">
        {found.map((item, i) => (
          <li key={item.to}>
            {(i === 0 || found[i - 1].kind !== item.kind) && (
              <p className="palette-group label">{groupName[item.kind]}</p>
            )}
            <button type="button" className={i === at ? "palette-item selected" : "palette-item"} onClick={() => go(item.to)}>
              <span>
                <span className={item.kind === "Host" ? "mono" : ""}>{item.name}</span>
                {item.host && <HostLabels host={item.host} />}
                {item.id && <span className="small muted mono"> {shortRun(item.id)}</span>}
              </span>
              {item.host ? (
                <Lamp state={hostState(item.host).lamp} label={hostState(item.host).label} />
              ) : item.state ? (
                <Lamp state={runLook(item.state).lamp} label={runLook(item.state).label} />
              ) : (
                <span className="tag">Page</span>
              )}
            </button>
          </li>
        ))}
        {found.length === 0 && <li className="muted small">Nothing matches.</li>}
      </ul>
      <p className="palette-foot small muted">
        <span>
          <kbd>↑</kbd> <kbd>↓</kbd> move · <kbd>Enter</kbd> open · <kbd>Esc</kbd> close
        </span>
        <span>
          Try <span className="mono">web-01</span>, a run or <span className="mono">approvals</span>
        </span>
      </p>
    </Dialog>
  );
}

function HostLabels({ host }: { host: Host }) {
  const labels = Object.entries(host.metadata.labels ?? {}).slice(0, 2);
  if (labels.length === 0) return null;
  return <span className="small muted mono"> {labels.map(([k, v]) => `${k}=${v}`).join(" · ")}</span>;
}
