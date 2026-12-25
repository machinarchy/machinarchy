import type { Environment } from "../api";
import { Where } from "../components/Where";
import { visible } from "../visible";
import type { Caution } from "./caution";

/** What a person should know before a command runs on these hosts. It blocks nothing. */
export function Careful({ about, hosts, environments }: { about: Caution; hosts: string[]; environments: Environment[] }) {
  const [before, after] = about.what.split("{hosts}");
  return (
    <p className="caution small">
      <strong>Careful.</strong> {before}
      <strong>
        {hosts.length === 0 ? "the hosts" : hosts.length === 1 ? visible(hosts[0]) : `${hosts.length} hosts`}
        <Where environments={environments} />
      </strong>
      {after} {about.then}
    </p>
  );
}
