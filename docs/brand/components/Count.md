# Count

A small grey pill with a number: hosts in a list, items in a sidebar, open approvals.

- Neutral by default (`surface-raised`, `ink-muted`). A count is information, not an alarm.
- `tone="attention"` only when the number is things waiting on the person looking, such as Approvals. Then it is yellow.
- Never orange. Orange is the brand and the main button.
- Props: `tone` (`neutral` | `attention`), `children` (the number).
