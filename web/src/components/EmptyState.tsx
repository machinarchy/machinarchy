import type { ReactNode } from "react";
import { Rivet } from "./Rivet";

// What a page shows when it has nothing yet. A search or filter that matches
// nothing is not this: say so in plain text.
export function EmptyState({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="card empty">
      <Rivet />
      <h2 className="heading">{title}</h2>
      {children}
    </section>
  );
}
