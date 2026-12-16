import { useEffect, useState, type ReactNode } from "react";

// Grey shapes in the layout of the page. They appear only after 300 ms, so a
// fast load just appears.
export function Skeleton({ children }: { children: ReactNode }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setSlow(true), 300);
    return () => clearTimeout(timer);
  }, []);
  return slow ? (
    <div className="skeleton" aria-hidden="true">
      {children}
    </div>
  ) : null;
}

/** Lines of the given widths, in percent. */
export function Lines({ widths }: { widths: number[] }) {
  return (
    <>
      {widths.map((width, i) => (
        <span key={i} className="skel" style={{ width: `${width}%` }} />
      ))}
    </>
  );
}
