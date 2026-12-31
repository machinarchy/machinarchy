import { useLayoutEffect, useRef, type ReactNode } from "react";
import { useSearchParams } from "react-router";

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

/** What a column is sorted by. `down` is for one that is read from its largest or newest end first. */
export interface OrderColumn<T> {
  value: (row: T) => string | number | undefined;
  down?: boolean;
  /** The two orders in words, for a phone: from the smallest end, and from the largest. */
  words: [up: string, down: string];
}

/**
 * The order of a list, in the address as ?sort=name or ?sort=-name. Without one
 * the rows stay as they come, which is the start of the list; `start` names the
 * column that this already is, if there is one. A column sorts one way, then the
 * other way, then back to the start.
 */
export function useOrder<T>(columns: Record<string, OrderColumn<T>>, start = "") {
  const [params, setParams] = useSearchParams();
  const name = (key: string) => key.replace(/^-/, "");
  const asked = params.get("sort") ?? "";
  const now = Object.hasOwn(columns, name(asked)) && asked !== start ? asked : start;
  const set = (sort: string) =>
    setParams((before) => {
      const after = new URLSearchParams(before);
      if (sort && sort !== start) after.set("sort", sort);
      else after.delete("sort");
      return after;
    });
  return {
    /** Not the start of the list. */
    changed: now !== start,
    direction: (key: string) => (name(now) !== key ? undefined : now.startsWith("-") ? "descending" : "ascending") as "ascending" | "descending" | undefined,
    press: (key: string) => {
      const [first, second] = columns[key].down ? [`-${key}`, key] : [key, `-${key}`];
      set(now === first ? second : now === second ? start : first);
    },
    reset: () => set(""),
    now,
    set,
    /** Every order but the start, each column with the one first that its head gives first. */
    choices: Object.entries(columns)
      .flatMap(([key, { down, words }]) => {
        const both = [{ sort: key, words: words[0] }, { sort: `-${key}`, words: words[1] }];
        return down ? both.reverse() : both;
      })
      .filter(({ sort }) => sort !== start),
    /** Takes everything else out of the address: the order is no filter, so it stays. */
    clearFilters: () => setParams(now === start ? {} : { sort: now }),
    /** Rows with nothing in the column are last both ways, and equal ones keep their order. */
    sort: (rows: T[]): T[] => {
      if (now === start) return rows;
      const { value } = columns[name(now)];
      const way = now.startsWith("-") ? -1 : 1;
      return rows
        .map((row) => ({ row, by: value(row) }))
        .sort(({ by: a }, { by: b }) => {
          if (a === undefined || b === undefined) return Number(a === undefined) - Number(b === undefined);
          return way * (typeof a === "string" ? a.localeCompare(String(b)) : a - Number(b));
        })
        .map(({ row }) => row);
    },
  };
}

type Order = Omit<ReturnType<typeof useOrder>, "sort">;

/** The head of a column that can be sorted. The arrow is drawn, so the name stays the name. */
export function SortHead({ order, by, children }: { order: Order; by: string; children: string }) {
  return (
    <th aria-sort={order.direction(by)}>
      <button type="button" className="sort" onClick={() => order.press(by)}>
        {children}
      </button>
    </th>
  );
}

/** The orders as one field, for a phone: it has no room for the heads of the columns. */
export function SortField({ order, start }: { order: Order; start: string }) {
  return (
    <label className="sort-field small muted">
      Sort
      <select className="field" value={order.changed ? order.now : ""} onChange={(e) => order.set(e.target.value)}>
        <option value="">{start}</option>
        {order.choices.map(({ sort, words }) => (
          <option key={sort} value={sort}>
            {words}
          </option>
        ))}
      </select>
    </label>
  );
}
