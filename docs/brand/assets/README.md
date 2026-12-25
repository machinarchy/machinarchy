# Assets

Every file here is an SVG, except the ready-made pictures at the end. Single-ink files name their colour, because an `<img>` cannot recolour them.

## Logos

The logo is "Ordered anarchy" ([ADR-109](../../adr/ADR-109-logo-ordered-anarchy.md)): an ember M breaking out of a steel gear ring, which drives two small rust gears.

- `machinarchy-mark.svg`: the full mark in ember (#FF8A00), steel (#9AA0A8) and rust (#B5502A). Use on `ground`, `surface` and other dark grounds.
- `machinarchy-mark-on-light.svg`: the same with a darker steel ring (#5F656D), for light grounds.
- `machinarchy-mark-ink.svg`: the full mark in one ink, #1B1E23 (`ink` of the light theme). Use in one-colour print.
- `machinarchy-mark-light.svg`: the full mark in one ink, #F2EFEA. Use on photos, ember fills or very dark art.
- `machinarchy-mark-small.svg`: the M in its ring without the two small gears, for 32 px and below (favicon, top bar, avatars). Its ring turns #5F656D when the viewer's system is in light mode, so one file serves both.
- `machinarchy-lockup-on-dark.svg`: the full mark plus the MACHINARCHY wordmark in Chakra Petch, with #E9E6E1 text. Use in headers and banners on dark grounds.
- `machinarchy-lockup-on-light.svg`: the same lockup with #1B1E23 text and the darker ring, for light grounds.

The lockups hold the wordmark as shapes, so they need no font.

## Mascot: Rivet

- `rivet-head.svg`: Rivet's head, with iron body (#3A4048), ember lamp eyes, a small smile, a bolt on each cheek (the right one is rust) and a rust patch. This is his face in every drawing. Use it for the CLI banner art, empty states and stickers.
- `rivet-with-banner.svg`: Rivet standing and carrying the rust banner with the logo's sign. This is the hero illustration for the README header and release posts. It works on light and dark grounds.
- `rivet-poses.svg`: the ten poses with their names, on no ground. In the product he is the `Rivet` component.

Rivet never appears next to real failures, in tables or in dialogs.

## Banner

- `banner.svg`: the rust banner (#B5502A, fold #8E3E20) on its rod, carrying the logo's sign: the ember M in its steel ring. Use it for section starts in docs, release notes and slides.
- `flag.svg`: a 16px rust flag in a single ink, #B5502A. It marks a host that needs a person (key approval, failed check) in lists and docs. In the product, the `Flag` component draws it inline in `attention`.

## Ready-made pictures

These are PNG, because GitHub and most sites take no SVG there. Their drawings, with the words still editable, are in [`source/`](source/README.md), which also says how to make a PNG again.

- `github-avatar.png` (1024 × 1024): the small mark on a dark ground. Upload it as the organization's avatar; every repository shows it too.
- `github-social-preview.png` (1280 × 640): the picture shown when someone shares a link to the repository. Upload it in the repository's Settings.
- `poster.png` (1600 × 900): for release posts and slides.
- `how-it-works-dark.png` and `how-it-works-light.png` (2400 × 1202): the four steps of a run, for the README and slides.

The banner and the repository icons of the organization page live in the [`.github` repository](https://github.com/machinarchy/.github), next to the page that shows them.
