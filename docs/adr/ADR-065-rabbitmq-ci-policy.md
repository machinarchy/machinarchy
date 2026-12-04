# ADR-065: RabbitMQ is tested in CI against a real server, with a required end-to-end agent run

**Status:** Accepted and implemented (step 13.2); owner approved 2026-11-28
**Date:** 2026-11-28
**Amended by:** [ADR-082](ADR-082-agent-delivery-port.md) (2026-12-04): see its §1, §4, §5 and §7
**Extends:** ADR-062 (broker engines), ADR-059 (agent gateway)

## Context

ADR-062 says RabbitMQ production use is not recommended until an end-to-end agent run on it exists. Today the broker contract (`internal/broker/rabbitmq`, `brokertest`) skips unless `MACHINARCHY_TEST_AMQP_URL` is set, CI starts no RabbitMQ, the e2e harness (`test/e2e`) runs only the NATS engine, and no test uses `amqps://`. A RabbitMQ regression would therefore merge unnoticed.

## Decision

1. **Contract in the main CI job.** The `verify` job adds a pinned `rabbitmq:4-management-alpine`-class service container (digest or exact tag, like the Postgres service) with a health check. It sets `MACHINARCHY_TEST_AMQP_URL` and `MACHINARCHY_REQUIRE_AMQP_TESTS=1`. With the require flag the contract fails instead of skipping, as `MACHINARCHY_REQUIRE_POSTGRES_TESTS` does for PostgreSQL. Local runs without the variable still skip.
2. **End-to-end agent run on RabbitMQ.** `test/e2e` gets an engine parameter: the existing agent test runs on `nats` (embedded server, unchanged) and on `rabbitmq` (the broker from item 1, a unique vhost or queue prefix per test so parallel tests do not collide). Engine-specific differences (no per-agent credentials, per-process dedupe) are asserted, not hidden. The RabbitMQ run is required in CI (`MACHINARCHY_E2E_REQUIRED=1` already applies) and skipped locally when the URL is unset.
3. **`amqps` test.** A test starts a TLS-enabled RabbitMQ with a generated test CA (a second service container is not needed: a `testcontainers`-free approach with a mounted config in a CI step, or an in-process TLS proxy in front of the plain listener). It proves: `amqps://` with `MACHINARCHY_BROKER_RABBITMQ_CA_FILE` connects, an untrusted CA is refused, and a plain `amqp://` URL is refused in production configuration (already covered by config tests; this adds the live connection). Which of the two TLS setups to use is an implementation choice for step 13.2; the ADR requires only that the three outcomes above are tested against a real TLS listener.
4. **No new dependency in the controller or CLI.** Test helpers live under `_test.go` files or `internal/broker/rabbitmq/rabbitmqtest`; the CLI dependency allowlist is unchanged.
5. **Policy for failures.** A RabbitMQ CI failure blocks merge like any other required check. Flaky tests are fixed or removed, never retried blindly. Upgrading the pinned image is a normal change with its own changelog entry.
6. **Docs.** After the e2e run is green, ADR-062's "not recommended until an end-to-end run exists" line and the README/ROADMAP status are updated in the same step, with the limits that remain (no per-agent credentials, per-process dedupe).

## Consequences

- CI time grows by the RabbitMQ container start (a few seconds) and one more e2e run.
- Contributors without Docker keep working: everything skips locally unless the URL is set. `make` gains no hard requirement.
- Kafka and other engines stay deferred (ADR-062); this policy is the template if one is added.
- What this does not prove: behavior under broker restarts, clustered or quorum-queue setups, and load. Those would be separate steps (see 14.1).
