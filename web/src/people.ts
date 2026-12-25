import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import { useShell } from "./components/Frame";
import { visible } from "./visible";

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
  const members = useQuery({ queryKey: ["members"], queryFn: api.members, enabled: me.role === "owner", retry: false });
  return (actor, start = false) => {
    if (!actor?.userId && !actor?.apiTokenId) return "Machinarchy";
    const name = members.data?.find((member) => member.id === actor.userId)?.username;
    const who = actor.userId === me.id ? (start ? "You" : "you") : name ? visible(name) : start ? "Another member" : "another member";
    return actor.apiTokenId ? `${who}, with an API token` : who;
  };
}
