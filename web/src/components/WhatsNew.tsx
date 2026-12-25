import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { api } from "../api";
import { NEWS } from "../news";
import { usePreference } from "../prefs";
import { useQuiet } from "../quiet";
import { useShell } from "./Frame";
import { Icon } from "./Icon";
import { REPOSITORY } from "./ReportProblem";

// Anything this browser has kept tells somebody who was here before from somebody new.
function knownHere(): boolean {
  try {
    return Object.keys(localStorage).some((key) => key.startsWith("machinarchy."));
  } catch {
    return false;
  }
}

/**
 * What changed for people, once after an update, for each person and browser.
 * Nothing on a new server, for somebody who is new here, or in Quiet mode.
 */
export function WhatsNew({ asked, onClose }: { /** Opened from the account menu. */ asked: boolean; onClose: () => void }) {
  const { me } = useShell();
  const [quiet] = useQuiet();
  const [seen, setSeen] = usePreference(`news.${me.id}`, "");
  // Read before this page keeps anything itself.
  const [known] = useState(knownHere);
  const hosts = useQuery({ queryKey: ["hosts", 0], queryFn: () => api.hosts() }).data;
  const box = useRef<HTMLElement>(null);

  const nothingToCompare = seen === "" && hosts !== undefined && (hosts.length === 0 || !known);
  useEffect(() => {
    if (nothingToCompare) setSeen(NEWS.id);
  }, [nothingToCompare, setSeen]);
  useEffect(() => {
    if (asked) box.current?.focus();
  }, [asked]);

  const due = !quiet && seen !== NEWS.id && !nothingToCompare && !!hosts?.length;
  if (!asked && !due) return null;
  const close = () => {
    setSeen(NEWS.id);
    onClose();
  };
  return (
    <section ref={box} tabIndex={-1} className="card news" aria-label="What's new">
      <header>
        <h2>What's new</h2>
        <button type="button" className="icon-button" aria-label="Close what's new" onClick={close}>
          <Icon name="close" size={16} />
        </button>
      </header>
      <ul>
        {NEWS.lines.map((line) => (
          <li key={line}>{line.split("`").map((part, i) => (i % 2 ? <code key={i}>{part}</code> : part))}</li>
        ))}
      </ul>
      <div className="chips">
        <button type="button" className="btn btn-sm" onClick={close}>
          Got it
        </button>
        <a className="btn btn-ghost btn-sm" href={`${REPOSITORY}/releases`} target="_blank" rel="noreferrer">
          All changes
        </a>
      </div>
    </section>
  );
}
