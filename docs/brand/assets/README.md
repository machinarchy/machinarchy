# Assets

Every file here is an SVG. Single-ink files name their colour, because an `<img>` cannot recolour them.

## Logos

The logo is "Ordered anarchy" ([ADR-109](../../adr/ADR-109-logo-ordered-anarchy.md)): an ember M breaking out of a steel gear ring, which drives two small rust gears.

- `machinarchy-mark.svg`: the full mark in ember (#FF8A00), steel (#9AA0A8) and rust (#B5502A). Use on `ground`, `surface` and other dark grounds.
- `machinarchy-mark-on-light.svg`: the same with a darker steel ring (#5F656D), for light grounds.
- `machinarchy-mark-ink.svg`: the full mark in one ink, #1B1E23 (`ink` of the light theme). Use in one-colour print.
- `machinarchy-mark-light.svg`: the full mark in one ink, #F2EFEA. Use on photos, ember fills or very dark art.
- `machinarchy-mark-small.svg`: the M in its ring without the two small gears, for 32 px and below (favicon, top bar, avatars). Its ring turns #5F656D when the viewer's system is in light mode, so one file serves both.
- `machinarchy-lockup-on-dark.svg`: the full mark plus the MACHINARCHY wordmark in Chakra Petch, with #E9E6E1 text. Use in headers and banners on dark grounds.
- `machinarchy-lockup-on-light.svg`: the same lockup with #1B1E23 text and the darker ring, for light grounds.

The lockups set the wordmark as text in Chakra Petch; outline it before print.

## Mascot: Rivet

- `rivet-head.svg`: Rivet's head, with iron body (#3A4048), ember lamp eyes and one rust bolt. Use it for the GitHub avatar, the CLI banner art, empty states and stickers.
- `rivet-with-banner.svg`: Rivet standing and carrying the rust banner with the logo's sign. This is the hero illustration for the README header, the GitHub org banner and release posts. Place it on `ground` (dark).

Rivet never appears next to real failures, in tables or in dialogs.

## Banner

- `banner.svg`: the rust banner (#B5502A, fold #8E3E20) on its rod, carrying the logo's sign: the ember M in its steel ring. Use it for section starts in docs, release notes and slides.
- `flag.svg`: a 16px rust flag in a single ink, #B5502A. It marks a host that needs a person (key approval, failed check) in lists and docs. In the product, the `Flag` component draws it inline in `attention`.
