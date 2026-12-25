# Reference components

A copy of the design system's own component code (the "Machinarchy" design system artifact), kept here so the web UI can port it.
It is a reference, not a library to import: `bundle.js` builds plain React elements on `window.React`, and `bundle.css` styles them with the variables in `../tokens.css`.

What to take from it:

- **Rivet** ([notes](Rivet.md)): the mascot in ten poses (wave, banner, cheer, rest, wrench, server, key, list, clock, look), drawn in code so every pose shares one body and one face. Each pose has a tight `viewBox` (`VIEW`).
- **EmptyState** ([notes](EmptyState.md)): Rivet, a title, a line of text and one action. Only for calm moments, never next to an error, an approval or danger.
- **Spinner** ([notes](Spinner.md)): two gears turning in tandem, with a text label or a hidden "Loading".
- **Button** ([notes](Button.md)): secondary by default, one `primary` per view, `ghost`, `danger` (asks again), `link`.
- **StatusLamp** ([notes](StatusLamp.md)): Rivet's two eyes plus words: `ok`, `attention`, `working`, `danger`, `idle`, `done`.
- **HostRow** ([notes](HostRow.md)): one host in a list; rows that need a person get a 3px `attention` bar and a Flag, never a tinted row.
- **Flag** ([notes](Flag.md)): the short reason a host needs a person, beside its lamp.
- **Count** ([notes](Count.md)): a grey number pill; yellow only for things waiting on you, never orange.
- **CommandPreview** ([notes](CommandPreview.md)): exactly what will run, argument by argument, always "shell off"; above every Run and Approve button.
- **ApprovalBanner** ([notes](ApprovalBanner.md)): a change waiting for a yes, with its `CommandPreview`, Approve and Reject.
- **Checkbox** ([notes](Checkbox.md)): a box to tick, with a third look, "some", for select all.
- **Switch** ([notes](Switch.md)): a setting that applies at once.
- **Field** ([notes](Field.md)) and **Select** ([notes](Select.md)): a label above, a hint or an error under it.
- **Segmented** ([notes](Segmented.md)): one choice out of two to four, all in sight.
- **Table** ([notes](Table.md)): rows with boxes, a select-all box and the yellow bar for a row that needs a person.
- **Chip** ([notes](Chip.md)): a filter with its count. **Tabs** ([notes](Tabs.md)): parts of one thing.
- **Dialog** ([notes](Dialog.md)), **Drawer** ([notes](Drawer.md)), **Popover** ([notes](Popover.md)) and **Menu** ([notes](Menu.md)): everything that floats.
- **Notice** ([notes](Notice.md)): "Run started", bottom right; never for something that waits for a person.
- Lamps (`.mx-eyes`, `.mx-lamp-*`), the blink, glow and wave animations, the `prefers-reduced-motion` rules, and Quiet mode (`.mx-quiet` hides Rivet and the voice lines).

When porting to TypeScript, keep the drawing, the class names and the motion rules; replace `dangerouslySetInnerHTML` with JSX SVG where practical.
