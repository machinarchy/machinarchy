import { useLayoutEffect, useRef, type ReactNode } from "react";

/**
 * A table that also fits a phone. There is no room for columns there, so each
 * row is a block: the first cell is its title, and every other cell is a line
 * with the name of its column. "brief" is for a long list: the state, and the
 * rest in one quiet line without names. The look is in styles.css.
 */
export function Table({ label, brief, className = "", children }: { label?: string; brief?: boolean; className?: string; children: ReactNode }) {
  const table = useRef<HTMLTableElement>(null);
  // The head is not shown on a phone, so each cell carries the name of its column.
  useLayoutEffect(() => {
    const names = [...table.current!.querySelectorAll("thead th")].map((th) => th.textContent ?? "");
    for (const row of table.current!.querySelectorAll<HTMLTableRowElement>("tbody tr")) {
      [...row.cells].forEach((cell, n) => names[n] && (cell.dataset.column = names[n]));
    }
  });
  return (
    <table ref={table} className={["card table fits", brief && "brief", className].filter(Boolean).join(" ")} aria-label={label}>
      {children}
    </table>
  );
}
