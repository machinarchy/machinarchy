import { useEffect, useState } from "react";
import { duration } from "../status";

// How long the work of a run took, from its start: waiting for approval or in
// the queue is not part of it. Nothing for a run that never started. label
// stands before the time of a finished run.
export function Took({ startedAt, finishedAt, state, label = "" }: { startedAt?: string; finishedAt?: string; state: string; label?: string }) {
  const running = !!startedAt && !finishedAt && (state === "Running" || state === "CancelRequested");
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!running) return;
    const tick = () => setNow(Date.now());
    tick();
    const timer = setInterval(tick, 1_000);
    return () => clearInterval(timer);
  }, [running]);
  if (!startedAt) return null;
  const start = Date.parse(startedAt);
  if (finishedAt) return <>{label + duration(Date.parse(finishedAt) - start)}</>;
  return running ? <>running for {duration(now - start)}</> : null;
}
