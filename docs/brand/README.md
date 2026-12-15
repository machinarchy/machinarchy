# Brand

<p align="center"><img src="assets/rivet-with-banner.svg" alt="Rivet, the Machinarchy mascot, carrying the rust banner with the gear emblem" width="200"></p>

*The machines have organized. They still ask first.*

Machinarchy is a self-hosted control plane that runs audited, shell-free work across a fleet of Linux hosts. The brand lives in a quiet post-apocalyptic world of iron, rust and orange lamplight, where careful machines rebuild order after the chaos and never move without a person's signal. Use this system for the web UI, the README and docs, the CLI's colours, and anything Machinarchy publishes.

## The idea in one breath

- **Born from anarchy. Built for order.** The world was chaos: scripts nobody remembered, servers nobody dared touch. The machines got organized.
- **Humans decide, machines do the heavy lifting.** Every change is previewed, approved and written down.
- **One gear drives many.** The control plane turns, and every host turns with it, in step.

The story lives in the logo, the mascot, illustrations and the words. **The screens stay calm**: no rust textures, no grunge, no dark-city art behind tables. People use this tool when something is on fire, and it must be the calmest thing on their screen.

## Content fundamentals

**Voice:** calm, plain, a little dry. Like a reliable colleague in a workshop who has seen everything and is never in a hurry. Friendly, never cute in serious places; funny only where nothing is at stake (empty states, 404, `machinarchy version`).

- Say what happened, then the one next step. "web-14 is waiting for a key approval. Run `machinarchy hosts trust web-14`."
- Sentence case everywhere: buttons, headings, tabs. Capitals only in the wordmark and the `label` style (transport and environment tags).
- Verbs first on buttons, up to three words: "Approve run", "Trust key", "Retry failed hosts".
- Use "you" and "your". The product never says "I", except the mascot, Rivet, in empty states and the CLI banner.
- Count things exactly: "3 hosts", never "some hosts". Name hosts in `code`.
- Never threaten, rush or blame: no "obey", "replaced", "fatal", "!". Errors say what failed and what to do: "Couldn't reach web-09 over SSH. Check its address or firewall, then retry."
- No emoji in the product. Status is carried by lamps plus words.

**Words we use:** host, run, approval, preview, plan, drift, flag (a host that needs attention), banner (a change waiting for a yes). **Words we avoid:** army, obey, authority, overlord, master/slave, magic, simply, just, seamless.

**Taglines:**
- Primary: *The machines have organized. They still ask first.*
- Secondary: *Born from anarchy. Built for order.*
- Sign-off: *Bringing order to machines, one host at a time.*
- Easter egg only (`machinarchy version`, 404 page): *The machines have organized. Unfortunately for humanity, they are better at it.*

## Visual foundations

**Colour.** Dark theme first, light theme an equal. The UI is mostly `ground`, `surface` and `line` with `ink` text: neutral iron greys. `ember` (#FF8A00) is the brand. Spend it on: the logo, the one primary button per view, and lamps that are lit. Everything else stays grey.
- Text: `ink` and `ink-muted` on `ground`, `surface`, `surface-raised` (4.5:1 or more in both themes).
- Orange text is `ember-text`, never `ember` (ember on white is 2.4:1). Text on an ember fill is `on-ember`.
- "Waiting for a person" uses `attention` for lamps and flags, and `ember-soft` as the tint behind the row or banner.
- Health uses `ok` and `danger`, always with a word or icon beside the lamp; they also differ in lightness, so they hold up for colour-blind readers.
- `rust`, `rust-deep`, `steel` and `iron` belong to illustration, the logo, the banner and the flag. Never use them for text or large UI areas.

**Type.**
- `display` and `title` are set in Chakra Petch: squared, industrial, friendly at large sizes. Use it for page titles and hero lines only.
- Everything else is Figtree (`heading`, `body`, `body-strong`, `small`): open and very legible.
- Machine things are in Martian Mono (`code`): host names, addresses, commands, fingerprints, output. Tiny uppercase tags use `label`.

All three are free Google Fonts.

**Shape.** Slightly squared corners, like cut steel plate: `radius-md` (6px) for controls and rows, `radius-lg` (12px) for cards, `radius-sm` for chips. Round shapes (`radius-pill`) are reserved for status lamps, the robot's eyes.

**Borders over shadows.** Cards and rows are separated by a 1px `line`. Only floating things (menus, drawers, the command palette) get `shadow-raised`.

**Spacing.** A 4px base: `space-1` through `space-12`. Host lists are dense (`space-3` vertical row padding); pages breathe (`space-8` gutters).

**Motion.** Little and meaningful. The logo's gears turn slowly while a run is working; a lamp in the `working` state pulses. Nothing else moves. Respect reduced-motion settings: no turning, no pulsing.

**Focus.** A solid 2px `focus` ring with a 2px offset on every interactive element, at least 3:1 on every surface.

## The marks

- **Logo:** the crowned gear driving two smaller gears. [`machinarchy-mark.svg`](assets/machinarchy-mark.svg) (ember and steel) on dark grounds; `machinarchy-mark-ink.svg` on light grounds and in one-colour print; `machinarchy-mark-light.svg` on photos or ember. Keep clear space equal to the small gear's width. Never rotate, recolour the crown, or add effects. Exception: in the product, the gears may turn while work runs.
- **Lockups:** `machinarchy-lockup-on-dark.svg` and `machinarchy-lockup-on-light.svg` set the wordmark in Chakra Petch capitals. They use the font by name; convert the text to outlines before printing.
- **Mascot, Rivet:** a small, slightly rusty robot with two ember lamp eyes (`assets/rivet-head.svg`). Rivet appears in docs, empty states, the CLI banner, stickers and the GitHub avatar. Never in tables, dialogs or error states about real failures. Its eyes are the status lamps: both lit means all is well.
- **Banner:** a rust banner carrying the gear emblem ([`banner.svg`](assets/banner.svg)). Rivet carries it in the hero illustration ([`rivet-with-banner.svg`](assets/rivet-with-banner.svg)) for the README header, GitHub org banner and release posts. In docs, a small banner marks section starts. In the product, the idea becomes the `ApprovalBanner` (a change raised for a yes) and the `Flag` (a host that needs a person).

## Iconography

- Use Tabler Icons (outline, 1.75 stroke, 20px in UI, 16px in dense rows), coloured with `ink-muted`, or `ink` when active.
- Draw no new icons except the brand's own: the flag ([`flag.svg`](assets/flag.svg)), the gear mark and the lamp eyes.
- No emoji.

## Components

The web UI's first components will be built when stage K4 starts. The [Machinarchy design system](https://claude.ai/artifact/DQAo91zYcGseD1iQaZs88Y) (private to its owner until shared) holds starter pieces with live previews.

## Files here

- [LORE.md](LORE.md): the story behind the name.
- [tokens.json](tokens.json): every colour (dark and light), type style, spacing step, radius and shadow, with a usage note for each.
- [tokens.css](tokens.css): the same tokens as CSS custom properties, generated from `tokens.json`.
- [assets/](assets/README.md): the logo, lockups, mascot, banner and flag as SVG, with notes on each.
