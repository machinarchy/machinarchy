import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useNavigate } from "react-router";
import { api, type Host } from "../api";
import { useRecentHosts } from "../recent";
import { runLook, runTitle, shortRun, taskName } from "../run/states";
import { hostState } from "../status";
import { Dialog } from "./Dialog";
import { Lamp } from "./Lamp";

// Only pages that exist: the sidebar hides the rest until their stage.
const pages: { name: string; to: string; text?: string }[] = [
  { name: "Hosts", to: "/hosts" },
  { name: "Runs", to: "/runs" },
  { name: "Approvals", to: "/approvals" },
  { name: "Configurations", to: "/configurations" },
  { name: "Files", to: "/files" },
  { name: "Assignments", to: "/assignments" },
  { name: "Plans and applies", to: "/plans" },
  { name: "Rollouts", to: "/rollouts" },
  { name: "Policies", to: "/policies" },
  { name: "Compliance", to: "/compliance" },
  { name: "Imports", to: "/imports", text: "Imports import a file export yaml" },
  { name: "Workflows", to: "/workflows" },
  { name: "Templates", to: "/templates" },
  { name: "Schedules", to: "/schedules" },
  { name: "Groups", to: "/groups" },
  { name: "Settings", to: "/settings" },
  { name: "Members", to: "/settings/members", text: "Members people invite users roles rights who may do what" },
  { name: "Settings: Server", to: "/settings/server" },
  { name: "Your account", to: "/account", text: "Your account change password where you're signed in sessions sign out everywhere" },
  { name: "Two-factor sign-in", to: "/account/two-factor", text: "Two-factor sign-in second factor 2fa code authenticator phone recovery codes" },
  { name: "Get the CLI", to: "/cli", text: "Get the CLI command line download install terminal" },
  { name: "Setup guide", to: "/start", text: "Setup guide help start" },
  { name: "The words used here", to: "/words", text: "The words used here help glossary" },
];

type Found = { name: string; to: string; kind: "Recent" | "Host" | "Run" | "Page"; host?: Host; id?: string; state?: string; text?: string };
const groupName = { Recent: "Recently opened", Host: "Hosts", Run: "Runs", Page: "Pages" };

export function Palette({ hosts, phone, onClose }: { hosts: Host[]; phone: boolean; onClose: () => void }) {
  const navigate = useNavigate();
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const wanted = text.trim().toLowerCase();
  // The newest runs only: the Runs page has the rest. A failed read leaves hosts and pages searchable.
  const runs = useQuery({ queryKey: ["palette-runs"], queryFn: () => api.runs(""), staleTime: 10_000 });
  // Only the hosts the API gives this person: one they can no longer see drops out.
  const recent = useRecentHosts().flatMap((id) => hosts.find((h) => h.metadata.id === id) ?? []);
  const asHost = (kind: "Recent" | "Host") => (h: Host): Found => ({ name: h.metadata.name, to: `/hosts/${h.metadata.id}`, kind, host: h });
  const pageItems = pages.map((p): Found => ({ ...p, kind: "Page" }));
  // Nothing typed: back to where you were. Otherwise everything that matches.
  const found: Found[] =
    !wanted && recent.length > 0
      ? [...recent.map(asHost("Recent")), ...pageItems]
      : [
          ...hosts.map(asHost("Host")),
          ...(runs.data?.items ?? []).map(
            (r): Found => ({
              name: runTitle(r),
              to: `/runs/${r.id}`,
              kind: "Run",
              id: r.id,
              state: r.state,
              text: `${runTitle(r)} ${r.title ?? ""} ${taskName(r.task)} ${r.task} r-${r.id} ${r.state}`,
            }),
          ),
          ...pageItems,
        ]
          .filter((item) => (item.text ?? item.name).toLowerCase().includes(wanted))
          .slice(0, 12);
  const go = (to: string) => {
    onClose();
    navigate(to);
  };

  return (
    <Dialog label="Search or jump to" className="palette" onClose={onClose}>
      <div className="palette-head">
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
            if (e.key === "Enter" && found[at]) {
              // Closing puts the focus back on the button that opened the search,
              // and the same Enter would press it again.
              e.preventDefault();
              go(found[at].to);
            }
          }}
        />
        {/* A phone has no Esc key, and the window covers the whole screen. */}
        {phone && (
          <button type="button" className="btn palette-close" onClick={onClose}>
            Close
          </button>
        )}
      </div>
      <ul className="palette-list">
        {found.map((item, i) => (
          <li key={item.to}>
            {(i === 0 || found[i - 1].kind !== item.kind) && (
              <p className="palette-group label">{groupName[item.kind]}</p>
            )}
            <button
              type="button"
              className={i === at ? "palette-item selected" : "palette-item"}
              // The arrows can mark a row below the edge of the list.
              ref={i === at ? (row) => row?.scrollIntoView?.({ block: "nearest" }) : undefined}
              onClick={() => go(item.to)}
            >
              <span>
                <span className={item.host ? "mono" : ""}>{item.name}</span>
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
