# ADR-100: Production requires the agent client certificate unless the owner sets `optional`

**Status:** Accepted 2026-12-11 (owner confirmed the option, roadmap 87.6; recorded in roadmap 120.9). Proposed 2026-12-11. Decides D16 as the owner confirmed it (option (a)).
**Date:** 2026-12-11
**Amended by:** [ADR-135](ADR-135-agents-join-with-one-paste.md) (2026-12-27, not built yet): §3, `required` works without certificate files
**Decides:** `docs/product/product-vision.md` D16 (should production require agent client certificates?): the default becomes `required` in production
**Amends:** ADR-069 (Decision §1: enforcement was off unless `required` was set; the default is now `required` in production, and the status text "no released agent presents a certificate" is corrected), ADR-050 (the note that the controller side is "enforced only with `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required`"), ADR-079 (Consequences: "No released agent presents one yet")
**Builds on:** ADR-050, ADR-059, ADR-069, ADR-079

## Context

- ADR-069 made the client certificate the connection-level proof of the agent identity key, but shipped it as `optional`, so a call without a certificate was accepted and production ran without mutual TLS unless the owner knew to change the setting.
- ADR-069 and ADR-079 say no released agent presents a certificate. That stopped being true: agents from 0.2.0 present one over TLS (agent `CHANGELOG.md`; `docs/operator/agents.md`). Secret values already require the certificate whatever the setting says (ADR-079 §3).
- The controller supports agents from 0.4.0 (`agent_version_unsupported` in `docs/operator/runbook.md`), so every supported agent presents a certificate when the listener has TLS.

## Decision

1. `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` unset means `required` in production when the agent gRPC listener is served (`MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR` set, which production already pairs with TLS files). In every other case unset means `optional`: development, a gateway without the listener, or the gateway off.
2. An explicit `optional` or `required` is kept in every environment. `optional` in production is allowed and silent: it is the supported way back for installations that still run an agent without a certificate or a proxy that terminates TLS (ADR-069 constraint).
3. `required` still needs `MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE` and `_KEY_FILE`; production already demands them for a served listener, so the new default adds no new startup failure by itself.
4. Nothing else about the certificate changes: no CA, names and dates ignored, the key must equal the key of the signing agent (ADR-069 §1).

## Consequences

- An agent that does not present a certificate, and a TLS-terminating proxy in front of the listener, are refused after upgrading a production controller that did not set the variable. The upgrade note says to check `GET /api/v1/agents` for `"clientCertificate": true` first, or to set `optional` until every agent is upgraded.
- Roll back by setting `optional`; no build or migration is involved.
- Production gets the connection-level proof of identity without a setting. It still does not protect against a stolen identity key (ADR-069).
- The `optional` escape remains a deploy-time choice and is not logged. A startup warning like ADR-098's was not added; it can follow if installations are found staying on `optional`.

## Alternatives considered

- **Keep `optional` and correct the ADRs (D16 b):** no breakage, but production stays without enforced mutual TLS by default.
- **Refuse `optional` in production:** closes the escape, but locks out installations behind a TLS-terminating proxy, which ADR-069 names as a supported shape.
