# Drawer

A panel from the right for a longer task beside the list, such as Run on hosts.

- 600px wide, the full height; on a phone the full width. Its head and footer stay, the middle scrolls.
- The footer always shows the main button and what it will do: "Run on 3 hosts".
- The same duties as a `Dialog`: focus goes in, stays, Esc closes, focus goes back.
- Closing never loses what was typed without asking.
- Props: `title`, `children`, `actions`, `aside`, `onClose`.
