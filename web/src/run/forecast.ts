import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api, type RunForecast, type RunPreview, type TargetRule } from "../api";

/** Nothing is asked for every letter that is typed. */
const PAUSE = 300;

export type Forecast =
  | { state: "none" }
  | { state: "checking" }
  /** The server did not say: an older one, a failure, or somebody who may not run there. */
  | { state: "unknown"; why?: "role" }
  | { state: "said"; run: RunForecast };

/**
 * What the server would do with this run now. It is advice: an answer that is
 * late, failed or for another run is never shown as one, and stops nothing.
 */
export function useForecast(run: RunPreview | undefined, targets: TargetRule | undefined): Forecast {
  const wanted = run && targets ? JSON.stringify({ targets, run }) : "";
  const [settled, setSettled] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setSettled(wanted), PAUSE);
    return () => clearTimeout(timer);
  }, [wanted]);
  const answer = useQuery({
    queryKey: ["run-forecast", settled],
    queryFn: () => {
      const asked = JSON.parse(settled) as { targets: TargetRule; run: RunPreview };
      return api.previewRun(asked.targets, asked.run);
    },
    enabled: settled !== "" && settled === wanted,
    retry: false,
    // The rules and the owners may have changed since the window was last open.
    gcTime: 0,
  });
  if (!wanted) return { state: "none" };
  if (settled !== wanted) return { state: "checking" };
  if (answer.error) return { state: "unknown" };
  if (!answer.data) return { state: "checking" };
  return answer.data.run ? { state: "said", run: answer.data.run } : { state: "unknown", why: "role" };
}
