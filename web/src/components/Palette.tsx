import { useState } from "react";
import { useNavigate } from "react-router";
import type { Host } from "../api";
import { Dialog } from "./Dialog";

const pages = [
  { name: "Hosts", to: "/hosts" },
  { name: "Configuration", to: "/configuration" },
  { name: "Automation", to: "/automation" },
  { name: "Settings", to: "/settings" },
];

export function Palette({ hosts, onClose }: { hosts: Host[]; onClose: () => void }) {
  const navigate = useNavigate();
  const [text, setText] = useState("");
  const [at, setAt] = useState(0);
  const wanted = text.trim().toLowerCase();
  const found = [
    ...hosts.map((h) => ({ name: h.metadata.name, to: `/hosts/${h.metadata.id}`, kind: "Host" })),
    ...pages.map((p) => ({ ...p, kind: "Page" })),
  ]
    .filter((item) => item.name.toLowerCase().includes(wanted))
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
            <button type="button" className={i === at ? "palette-item selected" : "palette-item"} onClick={() => go(item.to)}>
              <span className={item.kind === "Host" ? "mono" : ""}>{item.name}</span>
              <span className="tag">{item.kind}</span>
            </button>
          </li>
        ))}
        {found.length === 0 && <li className="muted small">Nothing matches.</li>}
      </ul>
    </Dialog>
  );
}
