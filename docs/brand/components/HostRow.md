# HostRow

One host in a fleet list: name, address, how it is reached, its lamp, and a flag when it needs someone. Rows that need a person get a 3px `attention` bar on their left edge and a Flag, so they can be found at a glance. Never tint the whole row.

- Props: `name`, `address`, `transport` (`agent` | `ssh`), `state` (a lamp state), `stateLabel`, `flag` (short reason text) and `onSelect`.
- Place rows inside a `.mx-hosts` container. Sort rows that need a person first, then failures, then the rest by name.
- Names and addresses are set in `code` (Martian Mono).
