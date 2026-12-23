# Menu

A floating list behind a button in the top bar, such as the account menu.

- Groups are split by a line: who you are, settings, places to go, and Sign out alone at the end.
- `MenuItem` is one line, 36px, with an outline icon. Sign out is an item like the others, not a big button, and not red: nothing is lost.
- Settings inside it apply at once: `Segmented` and `Switch`, never a dropdown inside a dropdown.
- Opens and closes with its button, closes with Esc and a click outside, and gives the focus back.
- Props: `Menu` takes `label`, `name`, `detail`, `children`; `MenuGroup` takes `children`; `MenuItem` takes `icon` (the path of a 24×24 outline icon), `href` or `onClick`.
