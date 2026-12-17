# Button

Buttons start or answer a piece of work; secondary is the default. Use `primary` (ember fill, `on-ember` text) at most once per view, for the thing the page is for: "Approve run", "Start run". `ghost` is for low-priority actions in dense rows and toolbars. `danger` (red text, filled red on hover) is for destructive actions, which always ask again before acting. `link` is a text button in `accent-text` for "View details" and similar.

- Pass `children` as the label: a verb first, sentence case, up to three words.
- Props: `variant` (`primary` | `secondary` | `ghost` | `danger` | `link`), `size` (`md` | `sm`), plus any button attribute.
- Never put two primary buttons side by side. Never disable a button without saying why next to it.
