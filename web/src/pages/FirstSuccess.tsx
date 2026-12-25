import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, type OperationSummary } from "../api";
import { InTerminal } from "../components/InTerminal";
import { Rivet } from "../components/Rivet";
import { Voice } from "../quiet";
import { hostCounts, runActive, shortRun } from "../run/states";

// useRuns reads the newest runs for the setup guide. It keeps looking while
// there is nothing to show yet, as a run may be started beside it.
export function useRuns(enabled = true) {
  return useQuery({
    queryKey: ["first-run"],
    queryFn: () => api.runs(""),
    enabled,
    refetchInterval: (q) => {
      const items = q.state.data?.items ?? [];
      return q.state.data && (items.length === 0 || items.some((run) => runActive(run.state))) ? 3_000 : false;
    },
  });
}

// firstSuccess is the one run that succeeded, while it can still be told that
// there is only one.
export function firstSuccess(page?: { items: OperationSummary[] | null; nextCursor?: string }): OperationSummary | undefined {
  const succeeded = (page?.items ?? []).filter((run) => run.state === "Succeeded");
  return !page?.nextCursor && succeeded.length === 1 ? succeeded[0] : undefined;
}

// FirstSuccess marks the first run that succeeded (ADR-103 §3).
export function FirstSuccess({ run, onDismiss }: { run: OperationSummary; onDismiss?: () => void }) {
  return (
    <section className="card note first-success" aria-label="First check passed">
      <Rivet pose="cheer" size={104} />
      <div>
        <h2 className="heading">Your first run succeeded</h2>
        <Voice>Welcome to the order.</Voice>
        <p className="small muted">
          {hostCounts(run.targets)}. The output is on the run's page, and stays there with who ran it and when.
        </p>
        <div className="chips">
          <Link className="btn btn-sm" to={`/runs/${run.id}`}>
            See the run
          </Link>
          {onDismiss && (
            <button type="button" className="btn btn-ghost btn-sm" onClick={onDismiss}>
              Got it
            </button>
          )}
        </div>
        <InTerminal label="Use it again: save this run as a template" commands={[`machinarchy templates create first-check --from-run ${shortRun(run.id)}`]} />
      </div>
    </section>
  );
}
