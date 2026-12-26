# ADR-077: Configurations are YAML or JSON with a versioned schema, and no templating

**Status:** Accepted 2026-12-03 (owner; roadmap 37.4). Proposed in roadmap 37.1. Implemented; see the index row for releases.
**Date:** 2026-12-03
**Amended by:** [ADR-132](ADR-132-configuration-files.md) (2026-12-26, not built yet): §2, `contentFile` in what is sent; §4, the document is stored encrypted
**Amended by:** [ADR-084](ADR-084-item-dependencies.md) (2026-12-09): document, versions
**Decides:** `docs/product/product-vision.md` D4 (configuration format)
**Builds on:** ADR-067 (no new DSL), ADR-068 (tagged protocol module), ADR-076 (names)

## Context

- Operators write configurations by hand, keep them in version control and read them at approval time.
- What is approved must be what is applied, so nothing may expand differently later or per host without showing in the plan.
- ADR-074 §1 keeps decisions in the controller and ADR-075 keeps one provider implementation on the host, so both sides need the same type definitions.

## Decision

### 1. The document

```yaml
apiVersion: machinarchy.io/config/v1
items:
  - id: motd
    type: file
    spec:
      path: /etc/motd
      content: "Managed by Machinarchy\n"
      mode: "0644"
```

- The top level holds `apiVersion` and `items` only. The name belongs to the Configuration resource (ADR-076), not to the document.
- Each item holds `id`, `type` and `spec`. An item may hold `requires`, a list of item `id`s (ADR-084); items run in a topological order, ties broken by document order, and a failed item skips only its dependents.
- `type` and `spec` shown here are an example. Each item type, with its fields and defaults, is defined when it is added.

### 2. Parsing

- Input is YAML or the equivalent JSON, one document.
- Refused: unknown fields, duplicate keys, anchors, aliases, merge keys, custom tags and a second document.
- Only JSON data types. A value whose type the schema declares as a string must be written as a string; for example `mode: 0644` is refused, not converted.
- No templating, variables, loops, conditionals, includes or per-host values.
- Bounds, checked before and after parsing: 256 KiB of submitted text, nesting depth 10, 100 items, 48 KiB of canonical document (§4) and 32 KiB of inline `content` per item. The last three keep one revision, with its fingerprints, inside the 64 KiB task input of the agent protocol. The controller's own 16 KiB limit on capability input does not apply to configuration tasks; the task policy table of stage R3 sets a limit per task.

### 3. Schema and versions

- Each item type has a JSON Schema and Go types in the protocol module (ADR-068), so the controller and executor validate the same shape. The controller never runs provider code.
- The controller validates on write and refuses an invalid revision whole, with the item `id` and field for every error, up to a bounded count. Errors never echo values.
- The executor validates the signed task input again and refuses what it does not know.
- `apiVersion` changes only for an incompatible change. Adding an item type or an optional field keeps it. A controller or executor that does not know a type or field refuses it (`unsupported_item`); it never ignores it.

### 4. Storage

The controller stores the normalized document (JSON canonicalized by RFC 8785, defaults not filled in) and its SHA-256, which plans and approvals refer to. The submitted text and its comments are not kept: version control is the place for them.

## Consequences

- Repetition between similar configurations is possible only by generating documents outside Machinarchy.
- Per-host differences need separate configurations and assignments. Parameters, if wanted, need their own decision with a rule for what the plan shows.
- Strict parsing refuses some valid YAML; the error says what to write instead.
- A new item type needs a protocol release before the controller accepts it, and old executors refuse it.
- Secrets in documents are decided separately (D9); until then no field may be treated as a secret value.

## Alternatives considered

- **Custom DSL:** rejected by ADR-067; a parser, tooling and documentation of its own.
- **CUE or HCL:** stronger typing and reuse, but a second language to learn and evaluate on the server, with no measured need.
- **YAML with templates:** familiar from other tools, but the approved text is no longer what runs, and rendering errors move to apply time.
- **JSON only:** simpler to parse, poor to write by hand and has no comments.
- **Ignore unknown fields:** easier upgrades, but a misspelled safety field would be silently dropped.
