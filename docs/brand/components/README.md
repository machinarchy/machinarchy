# Reference components

A copy of the design system's own component code (the "Machinarchy" design system artifact), kept here so the web UI can port it.
It is a reference, not a library to import: `bundle.js` builds plain React elements on `window.React`, and `bundle.css` styles them with the variables in `../tokens.css`.

What to take from it:

- **Rivet** ([notes](Rivet.md)): the mascot in five poses (wave, rest, wrench, banner, cheer), drawn in code so every pose shares one body. Each pose has a tight `viewBox` (`VIEW`).
- **EmptyState** ([notes](EmptyState.md)): Rivet, a title, a line of text and one action. Only for calm moments, never next to an error, an approval or danger.
- **Spinner** ([notes](Spinner.md)): two gears turning in tandem, with a text label or a hidden "Loading".
- Lamps (`.mx-eyes`, `.mx-lamp-*`), the blink, glow and wave animations, the `prefers-reduced-motion` rules, and Quiet mode (`.mx-quiet` hides Rivet and the voice lines).

When porting to TypeScript, keep the drawing, the class names and the motion rules; replace `dangerouslySetInnerHTML` with JSX SVG where practical.
