# ADR-109: The logo is "Ordered anarchy": an M breaking out of a gear ring that drives two small gears

**Status:** Accepted 2026-12-17 (owner)
**Date:** 2026-12-17
**Decides:** the Machinarchy logo, replacing the crowned gear
**Builds on:** ADR-103 (colour roles)

## Context

- The first logo, a crowned ember gear driving two steel gears, told the story ("one gear drives many") but read as a settings icon: a gear is the most common icon in software, and in the web UI it sat next to the Settings gear. Nothing in it pointed to the name.
- The brand's lore (`docs/brand/LORE.md`) is *Machine + Anarchy*: "Born from anarchy. Built for order." The owner compared nine marks (`Machinarchy logo ideas` design file, 2026-12-17) and picked this one.
- The brand already reserves ember for the logo and the one main button, and rust and steel for the logo, the banner and illustration (`docs/brand/README.md`).

## Decision

### 1. The mark

The anarchy sign, put in order. Its circle is a steel gear ring; its A is an ember **M** that breaks out of the ring at the top and bottom. The ring drives two small rust gears, the crew, in the same composition as the first logo. Each colour has one job: ember for the M, steel for the ring, rust for the crew. A thin cut separates the three, so a one-ink version still reads.

### 2. Two sizes

- **Full mark** (`machinarchy-mark.svg`, `-on-light`, `-ink`, `-light`, both lockups): above 32 px, in the README, banners, the sign-in page and print.
- **Small mark** (`machinarchy-mark-small.svg`): the M in its ring without the crew, at 32 px and below: the favicon, the top bar, avatars. It switches its ring to the darker steel in light mode by itself.

### 3. Where it shows

The banner and Rivet's banner carry the small mark as their emblem. In the web UI the size decides: the favicon, the top bar (28 px), the sign-in and invite pages' logo beside the name (32 px) and the phone view use the small mark; the loading screen (40 px) uses the full mark. The web UI design file shows the same.

## Consequences

- The logo now says the name, and the M breaking out of the gear keeps a small crown shape between its peaks, so it reads as an evolution of the first logo.
- Some people will read the anarchy sign as a punk or political symbol first. The lore turns it into the product's joke, and the owner accepted this.
- Two versions to keep in step instead of one. All are drawn from one script, so their shapes match.
- The design system and the web UI design file (exported to `docs/design/`) show the new mark; the web UI itself follows in roadmap 101.2c.

## Alternatives considered

- **Keep the crowned gear:** clear but generic, and confused with the Settings icon.
- **The Yard** (an M of 25 host boxes), **The Watch** (Rivet's visor), **The Banner**, **Bolted** (an M in a hex nut), **The Crown** (the M as a crown): each fits one line of the lore; none says the whole name. The Yard and The Crown are the best fallbacks.
- **Ordered anarchy without the small gears:** kept as the small mark; on its own it loses "one gear drives many".
