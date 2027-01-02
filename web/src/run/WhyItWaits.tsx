import type { ApprovalReason, Operation } from "../api";
import { Lamp } from "../components/Lamp";
import { visible } from "../visible";
import { held } from "./ApprovalBox";
import { roleMissingIn } from "./asking";

const inWords = (names: string[]) => {
  const all = names.map(visible);
  const last = all.pop();
  return all.length ? `${all.join(", ")} and ${last}` : last;
};

/** Why a run waits. That its author may not run it there comes first: the owner's yes takes the place of that right. */
export function WhyItWaits({ operation, asker }: { operation: Operation; asker?: string }) {
  const reasons: ApprovalReason[] = operation.spec?.approvalReasons ?? [];
  const missing = roleMissingIn(reasons);
  const rules = reasons.filter((r) => r.code !== "role" && r.code !== "asked").map(held);
  const who = asker ? visible(asker) : "Whoever asked";
  return (
    <>
      {missing.length > 0 && (
        <div className="gate must why-role">
          <Lamp state="attention" label="" />
          <div className="gate-words">
            <strong>{operation.createdBy?.apiTokenId ? `The API token of ${asker ? who : "whoever asked"} may not run commands in ${inWords(missing)}.` : `${who} may only look in ${inWords(missing)}.`}</strong>
            <p className="small gate-short">Your yes starts this one run as it is shown. It gives them no right to run more.</p>
          </div>
        </div>
      )}
      {rules.length > 0 && <p className="small muted">A rule here asks for approval for {rules.join(", and for ")}.</p>}
      {reasons.some((r) => r.code === "asked") && missing.length === 0 && <p className="small muted">{who} asked for approval by choice.</p>}
    </>
  );
}
