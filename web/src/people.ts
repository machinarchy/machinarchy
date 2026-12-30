import { useQuery } from "@tanstack/react-query";
import { api, type Member } from "./api";
import { useShell } from "./components/Frame";
import { visible } from "./visible";
import { may } from "./may";

export interface Actor {
  userId?: number;
  apiTokenId?: number;
}

/**
 * Names who did something. The server sends a number, and only an owner may read
 * who the members are. No number at all is the server itself, such as its own
 * drift check. start says that a line or a cell begins with it.
 */
export function useWho(): (actor?: Actor, start?: boolean) => string {
  const { me } = useShell();
  const members = useQuery({ queryKey: ["members"], queryFn: api.members, enabled: may(me).owner, retry: false });
  return (actor, start = false) => {
    if (!actor?.userId && !actor?.apiTokenId) return "Machinarchy";
    const name = members.data?.find((member) => member.id === actor.userId)?.username;
    const who = actor.userId === me.id ? (start ? "You" : "you") : name ? visible(name) : start ? "Another member" : "another member";
    return actor.apiTokenId ? `${who}, with an API token` : who;
  };
}

const DAY = 24 * 60 * 60 * 1000;

/** ADR-122 §4: people set up within a day of the server's first account never wait for each other. */
export function firstDay(members: Member[] = []): boolean {
  const oldest = Math.min(...members.map((m) => Date.parse(m.createdAt ?? "")).filter((t) => !Number.isNaN(t)));
  return Date.now() - oldest < DAY;
}

/** From when somebody who is set up now may approve what the person who does it asks for (ADR-122 §1). */
export const mayApproveFrom = (now = Date.now()): string => new Date(now + 7 * DAY).toLocaleDateString(undefined, { day: "numeric", month: "long" });
