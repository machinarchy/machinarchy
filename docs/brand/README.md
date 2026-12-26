# Brand

<p align="center"><img src="assets/rivet-with-banner.svg" alt="Rivet, the Machinarchy mascot, carrying the rust banner with the Machinarchy sign" width="200"></p>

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

**Colour.** Dark theme first ("Night shift"), light theme an equal ("Day shift"). The UI is mostly `ground`, `surface` and `line` with `ink` text: warm iron greys, like dark steel, never cold navy (that reads as a cloud console). Each other colour has one job, so a glance tells you what something is:

| Role | Tokens | Used for |
|---|---|---|
| Brand | `ember`, `ember-text`, `on-ember` | The logo and the one main button per view. Nothing else. |
| Accent | `accent`, `accent-text`, `accent-soft` | Links, the focus ring and "working". Not selection. |
| Selection | `select`, `select-soft` | What you picked: the active tab and sidebar item, checked boxes, selected rows, chosen cards and chips, radios and switches that are on. |
| Needs you | `attention`, `attention-text`, `attention-soft` | Lamps, flags and counts for things waiting on a person. Rows that need you get a 3px left bar, never a tinted background. |
| Done | `done`, `done-text` | Approved and finished, a calm grey-green. |
| Health | `ok`, `danger` | Healthy and failed, always with a word beside the lamp. |

- Text: `ink` and `ink-muted` on `ground`, `surface`, `surface-raised` (4.5:1 or more in both themes).
- Orange text is `ember-text`, never `ember` (ember on white is 2.4:1). Text on an ember fill is `on-ember`.
- The top bar's Run button is a normal button with an orange ▶, so orange appears once per page.
- Counters are grey unless they count things waiting for you (then `attention`).
- `rust`, `rust-deep`, `steel` and `iron` belong to illustration, the logo, the banner and the flag. Never use them for text or large UI areas.

**Type.**
- `display` and `title` are set in Chakra Petch: squared, industrial, friendly at large sizes. Use it for page titles and hero lines only.
- Everything else is Figtree (`heading`, `body`, `body-strong`, `small`): open and very legible.
- Machine things are in Martian Mono (`code`): host names, addresses, commands, fingerprints, output. Tiny uppercase tags use `label`.

All three are free Google Fonts.

**Shape.** Slightly squared corners, like cut steel plate: `radius-md` (6px) for controls and rows, `radius-lg` (12px) for cards, `radius-sm` for chips. Round shapes (`radius-pill`) are reserved for status lamps, the robot's eyes.

**Borders over shadows.** Cards and rows are separated by a 1px `line`. Only floating things (menus, drawers, the command palette) get `shadow-raised`.

**Spacing.** A 4px base: `space-1` through `space-12`. Host lists are dense (`space-3` vertical row padding); pages breathe (`space-8` gutters).

**Motion.** Little and meaningful. The lamps are Rivet's eyes: `working` blinks slowly, `attention` glows, healthy stays still. Loading is two gears turning together. Rivet blinks now and then and waves the banner once after a first success. Nothing else moves. Respect reduced-motion settings: everything stops.

**Charm lives in calm moments only.** Rivet and friendly lines belong on empty pages, the first visit, a first success, sign in, 404 and `machinarchy version`. Errors, failed runs, approvals, danger confirmations, the audit log and settings stay plain. One Rivet per screen at most. A Quiet mode in the profile hides Rivet and the friendly lines.

**Loading, empty and error states.** Every page has all three, drawn on the "Loading and empty" page of the [web UI design file](https://claude.ai/artifact/6Ri8aQroe6pYaAfRWGbVJ9).

- *Loading:* the gear spinner always comes with words ("Loading hosts in production…"). Grey shapes in the layout of the page appear only after 300 ms, so a fast load just appears. What is already known (a host's name from the list) shows at once.
- *Empty:* a page with nothing yet gets Rivet, a title, one friendly line, one plain line and one main action, plus the CLI command. A filter that matches nothing is not empty: plain text that says why, and Clear filter.
- *Error:* plain, with a red edge, what happened, what to check and Retry. The hosts are never blamed for a page that failed. A server that cannot be reached gets its own page with what to check. No Rivet and no jokes.

**Focus.** A solid 2px `focus` ring (accent blue) with a 2px offset on every interactive element, at least 3:1 on every surface.

## The marks

- **Logo: Ordered anarchy** ([ADR-109](../adr/ADR-109-logo-ordered-anarchy.md)). The anarchy sign put in order: its circle is a steel gear, its A is an ember **M** that breaks out of the ring at the top and bottom, and the gear drives two small rust gears, the crew. Machine + Anarchy in one sign, and one gear turning the others. Each colour has one job: ember for the M, steel for the ring, rust for the crew. A thin cut keeps the three apart, so the one-ink versions still read.
  - [`machinarchy-mark.svg`](assets/machinarchy-mark.svg) on dark grounds; [`machinarchy-mark-on-light.svg`](assets/machinarchy-mark-on-light.svg) on light grounds; `machinarchy-mark-ink.svg` and `machinarchy-mark-light.svg` in one ink for print, photos and ember fills.
  - **Small mark** ([`machinarchy-mark-small.svg`](assets/machinarchy-mark-small.svg)): the sign without the crew, for 32 px and below: the favicon, the top bar, avatars. It follows the browser's light or dark setting by itself.
  - Keep clear space around it equal to the width of the larger small gear. Never rotate it, recolour a part, separate the M from its ring, or add effects. Exception: in the product, the gears may turn while work runs.
- **Lockups:** `machinarchy-lockup-on-dark.svg` and `machinarchy-lockup-on-light.svg` set the wordmark in Chakra Petch capitals. The letters are drawn as shapes, so they look the same where the font is missing, and in print.
- **Mascot, Rivet:** a small, slightly rusty robot with two ember lamp eyes (`assets/rivet-head.svg`). Rivet appears in docs, empty states, the CLI banner and stickers. The GitHub avatar is the logo, not Rivet ([`github-avatar.png`](assets/github-avatar.png)). Never in tables, dialogs or error states about real failures. Its eyes are the status lamps: both lit means all is well. It has one face everywhere: the smile, a bolt on each cheek (the right one is rust) and the rust patch. A pose changes the arms and what it holds, never the face or the body.
  - **Ten poses** ([picture](assets/rivet-poses.svg)): `wave` (hello, nothing here yet), `banner` (sign in, about), `cheer` (a first success), `rest` (quiet), `wrench` (nothing set up yet), `server` (hosts, groups), `key` (keys and access), `list` (templates, workflows, policies), `clock` (schedules), `look` (plans, reports, a page that is not there).
- **Banner:** a rust banner carrying the logo's sign, the M in its gear ring ([`banner.svg`](assets/banner.svg)). Rivet carries it in the hero illustration ([`rivet-with-banner.svg`](assets/rivet-with-banner.svg)) for the README header and release posts. In docs, a small banner marks section starts. In the product, the idea becomes the `ApprovalBanner` (a change raised for a yes) and the `Flag` (a host that needs a person).

## Iconography

- Pages have their own icons ([the set](../design/screens/IconSet.png)): cut corners like the letters of the name, two lamps where a machine is meant, no crown.
- Small controls (search, bell, close, chevron, collapse and the like) stay Tabler Icons (outline).
- All icons: 1.75 stroke, 20px in UI, 16px in dense rows, coloured with `ink-muted`, or `ink` when active.
- Draw no other new icons except the brand's own: the flag ([`flag.svg`](assets/flag.svg)), the logo and the lamp eyes.
- No emoji.

## Components

The web UI's components live in [`web/src`](../../web/src), first built in stage K1; they take every colour from [tokens.css](tokens.css). The [Machinarchy design system](https://claude.ai/artifact/DQAo91zYcGseD1iQaZs88Y) holds the components with live previews, including Rivet's poses, the empty state and the gear spinner. The [web UI design file](https://claude.ai/artifact/6Ri8aQroe6pYaAfRWGbVJ9) holds every screen. Both are private to their owner until shared.

## Files here

- [LORE.md](LORE.md): the story behind the name.
- [tokens.json](tokens.json): every colour (dark and light), type style, spacing step, radius and shadow, with a usage note for each.
- [tokens.css](tokens.css): the same tokens as CSS custom properties, generated from `tokens.json`.
- [assets/](assets/README.md): the logo, lockups, mascot, banner and flag as SVG, with notes on each.
- `screenshots/`: the Hosts and Approvals pages in both themes, and `demo-dark.gif` and `demo-light.gif`, a run from the choice of hosts, over the approval on a phone, to the page of the run, for the README. Take them again when those pages change.
- [components/](components/README.md): a copy of the design system's component code (Rivet, the empty state, the gear spinner, lamps), to port into `web/src`, not to import.
