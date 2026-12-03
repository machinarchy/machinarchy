# ADR-070: Custom facts in `system.facts`, and a separate package inventory capability

**Status:** Accepted 2026-12-02 (owner, as proposed; roadmap 29.3). The controller side of custom facts (29.4), of the package inventory (29.5) and of package selectors (29.6) is implemented.
**Found in 29.5:** a 200 KiB result passes the gateway and is stored whole, but run output keeps only its first 64 KiB, and the agent's default output limit (64 KiB) truncates larger servers. `rpm` under the agent's systemd sandbox is still unverified.
**Date:** 2026-12-02
**Extends:** ADR-057 (capability Operations), ADR-068 (protocol module)

## Context

- Product-vision B6 needs installed-package and operator-defined custom facts that selectors can use. Facts are observations, never desired state.
- `system.facts` output is capped at 16 KiB by both the agent and the controller. The SSH collector's reply is capped at 8 KiB.
- The protocol allows 256 KiB of output; an agent's default limit is 64 KiB. A server often has 600 to 1500 packages, so an inventory does not fit in `system.facts`.
- Everything a host reports is untrusted input.
- The controller ignores unknown fields in capability output, so new output fields do not break an older controller. The command envelope does not change.

## Decision

### 1. Custom facts

Static files, read as data and never executed or sourced (owner decision 2026-12-02).

- **Place:** `/etc/machinarchy/facts.d/*.facts`, not configurable from the controller.
- **Trust rule:** the directory and each file must be owned by root and not writable by group or others. A file must be a regular file; symbolic links are not followed. A file that fails the rule is skipped.
- **Format:** one `key=value` per line. Blank lines and lines starting with `#` are ignored. The value is the rest of the line, trimmed, without quote or escape processing. Files are read in name order and a later key wins.
- **Key:** `[a-z0-9]([a-z0-9_.-]*[a-z0-9])?`, at most 50 bytes, so that `facts.custom.<key>` is a valid selector key.
- **Value:** 1 to 128 bytes of UTF-8 without control characters.
- **Bounds:** 16 files, 8 KiB per file, 32 facts.
- **Skipped input:** anything over a bound, invalid or untrusted is left out and `custom_truncated` is set. The agent logs the file name, never the content. When the whole output would exceed 16 KiB, disks and interfaces are dropped first and custom facts last.
- **Secrets:** custom facts must not hold secrets. Anyone who can read the Host can read them, and run output and fact history keep them.

They travel in `system.facts` and are stored with the other facts, so the refresh schedule, retention and fact history (ADR-057 amendment, roadmap 29.2) apply unchanged. A value that changes at nearly every collection uses up the 100 history entries; this is documented, not prevented.

**SSH hosts:** supported. The built-in collector reads the same directory with the same rules and bounds, and its reply cap rises from 8 KiB to 16 KiB. The collector command stays a constant.

### 2. Package inventory

A new read-only capability `system.packages`, input `{}`.

- **Package managers:** installed packages from `dpkg-query` or `rpm`, run by fixed absolute path with fixed arguments and no shell. A host with neither fails the call; it does not report an empty inventory.
- **Container:** an agent running in a container does not offer the capability, because it would report the container's packages as the host's.
- **Bounds:** at most 5000 entries and 200 KiB, or the agent's own output limit if lower. Name at most 128 bytes, version at most 128, architecture at most 32, no control characters.
- **Truncation:** `truncated` is true whenever any installed package was left out. It is stored and shown.
- **Approval:** read-only, so it joins `runtime.info`, `system.facts` and `service.status` in the exemption from the target-count approval rule.
- **Refresh:** `MACHINARCHY_PACKAGES_REFRESH_INTERVAL`; unset is off, minimum `6h`, suggested `24h`. Same batching and audit as the facts refresh. Agents that do not list the capability are skipped.
- **Storage:** the latest inventory only, replaced as a whole in one transaction: a header per Host (collection time, manager, truncated) and one row per package. No package history. Removed with the Host. This needs a migration.
- **Show:** a separate Host read (API and CLI), not part of the host detail.
- **SSH hosts:** not supported in B6. Their package selectors behave as for any host without an inventory.

### 3. Selectors

| Selector | Meaning |
|---|---|
| `facts.custom.<key>=<glob>` | The custom fact matches |
| `facts.package.<name>` | The package is installed |
| `facts.package.<name>=<glob>` | Some installed version matches |
| `facts.package.<name>!=<glob>` | The package is installed and no installed version matches |
| `!facts.package.<name>` | The inventory is complete and does not list the package |

- Unknown stays unknown: `!=` and `notin` never match a missing value, as for other facts.
- `!facts.custom.<key>` matches a host without the value, including a host with no facts, as `!key` does today.
- `!facts.package.<name>` is **stricter**: a host with no inventory, or a truncated one, does not match. "Not installed" must not select a host nothing is known about. A truncated inventory still matches the packages it lists, but not `!=` or `notin`.
- Key names are matched exactly; values ignore case, as other facts do.
- A name outside the selector key grammar (for example one with `+`, or over 49 bytes) is stored and shown but cannot be selected.
- Selector values additionally accept `+` and `~`, which package versions use. There is no version ordering (`<`, `>`).
- A misspelled key cannot be detected. With `!` it can select many hosts; preview shows the result before a run.
- Only the packages a selector names are read when it is resolved.

### 4. Protocol changes (agent repository)

In `protocol/agentv1`, to be tagged `protocol/v0.1.2`:

- `SystemFacts`: `Custom map[string]string` (`custom,omitempty`), `CustomTruncated bool` (`custom_truncated,omitempty`).
- Constants for the custom bounds: facts 32, key 50, value 128.
- `CapabilitySystemPackages = "system.packages"`.
- `SystemPackages`: `collected_at`, `manager` (`dpkg` or `rpm`), `packages`, `truncated`.
- `Package`: `name`, `version`, `architecture`.
- Constants for the package bounds: 5000 entries, 200 KiB, name and version 128, architecture 32.

Agent behavior to implement: section 1 reading rules, section 2 capability, and both in the capability list sent to the controller. The controller validates every bound again and rejects a report that breaks one.

### 5. Compatibility

| Pair | Result |
|---|---|
| Older agent, newer controller | No custom facts; no `system.packages`; package selectors do not match |
| Newer agent, older controller | Extra `system.facts` fields are ignored; nothing asks for packages |
| Controller downgrade after the migration | Refused, as for every migration |

## Consequences

- Two roadmap steps follow the agent tag: custom facts (29.4), then packages (29.5).
- Package data is a detailed picture of a host and is as sensitive as the host record; it has the same read permission.
- Storage grows with hosts times packages (about 100,000 rows for 100 hosts with 1000 packages).
- To verify while implementing: the `rpm` database is readable under the agent's systemd sandbox; run output of 200 KiB passes the controller's message and storage limits; selector cost at the 100-host benchmark size.

## Alternatives rejected

- **Packages inside `system.facts`:** does not fit the cap, and would be collected and compared on every facts refresh.
- **Executable fact scripts:** runs operator code on every collection; ruled out by the owner.
- **Selecting packages from the stored JSON:** reads every inventory for each resolution.
- **Package history:** routine upgrades would exhaust any small bound; no requirement asks for it.
