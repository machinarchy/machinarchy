import type { UseMutationResult } from "@tanstack/react-query";
import { visible } from "../visible";

// The server's own answer to a refused decision, beside the buttons it is about:
// it names the reason, and from when an owner who must wait can approve
// (ADR-122). One decision serves every card of its kind, so only the item it was
// for shows it.
export function Refusal({ id, decision }: { id: string; decision: Pick<UseMutationResult<unknown, Error, { id: string }>, "error" | "variables"> }) {
  if (!decision.error || decision.variables?.id !== id) return null;
  return (
    <p className="alert" role="alert">
      {visible(decision.error.message)}
    </p>
  );
}
