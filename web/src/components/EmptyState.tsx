import type { ReactNode } from "react";
import { Rivet, type RivetPose } from "./Rivet";

// What a page shows when it has nothing yet: what the thing is for, and the one
// way to get the first. A search or filter that matches nothing is not this: say
// so in plain text.
export function EmptyState({ title, pose = "wrench", children }: { title: string; pose?: RivetPose; children: ReactNode }) {
  return (
    <section className="card empty">
      <Rivet pose={pose} />
      <h2 className="heading">{title}</h2>
      {children}
    </section>
  );
}
