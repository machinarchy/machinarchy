// What people notice after an update, in up to three lines. Written by hand: the
// changelog is made from commits and is not for users. Before a release with
// something to notice, replace the lines and give them a new id, the day they
// were written. Without a new id nobody sees anything (CONTRIBUTING.md). Text
// between two ` is a command.
export const NEWS = {
  id: "2026-12-29",
  lines: [
    "New servers can add themselves: run `machinarchy hosts join-tokens create` and use the script it prints.",
    "A server that was copied with its agent is noticed: neither machine gets work until an owner has settled it.",
    "A host whose agent is gone says \"Can't connect\" within seconds, and is ready again as soon as the agent is back.",
  ],
};
