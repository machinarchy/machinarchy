# Contributing

## Before changing code

Read [the architecture notes](docs/developer/architecture.md) and inspect the existing interfaces and migrations before adding dependencies or widening a package API. The [code map](internal/README.md) says what each `internal/` folder is for. Keep HTTP concerns in `internal/transport/http`, use cases in `internal/service`, domain contracts in `internal/domain`, and infrastructure adapters in their existing packages.

## Change workflow

1. Make the smallest change that fits the existing package boundaries.
2. Add or update SQL migrations for persistent schema changes. Migrations are embedded separately for SQLite and PostgreSQL. A new migration also raises `newestMigration` in `internal/store/upgrade_release_test.go`, and `lastRelease` when it is the first one after a release; the test says to what.
3. Keep API annotations beside the handlers and regenerate the checked-in contract with `make api-docs` when API behavior changes.
4. Format Go code with `gofmt` and run the relevant checks below.
5. Document configuration changes in `.env.example` and the README or operator guide.
6. If you move, rename or change the behaviour of a step named in a [walkthrough](docs/developer/flows/README.md), update that page in the same change: whoever changes the step owns its description.
7. Update [`ChangeLogAI.md`](docs/history/changelog-ai/ChangeLogAI.md) in the same change for every modification, feature, fix, or documentation/configuration update. Record only checks that were actually run and distinguish implemented work from planned work. It is the per-change log, holding the last 7 days (`scripts/dev/rotate-changelog.sh` moves older entries to the uncommitted `docs/ai/changelogs/`); [`CHANGELOG.md`](CHANGELOG.md) holds the release notes, which Release Please writes (never edit it by hand). The `pre-commit` hook rejects a commit without a change to that file, and one that stages the local-only `.plan/` (which holds the roadmap) or `.claude/commands/`; for a fixup or amend whose entry is already committed, use `CHANGELOG_CHECK=skip git commit ...`.
8. If people will notice the change in the web UI, say it in [`web/src/news.ts`](web/src/news.ts): up to three short lines, with the day as a new `id`. Everybody sees them once after the update (**What's new**). Lines that were in a release already make way for the new ones; leave the file alone when there is nothing to notice.

## Signed commits

Every commit must be signed, and GitHub must show it as **Verified**. Set it up
once, with an SSH or GPG key that is also added to your GitHub account as a
signing key:

```sh
git config --global gpg.format ssh   # omit for GPG
git config --global user.signingkey ~/.ssh/id_ed25519.pub
git config --global commit.gpgsign true
```

The `pre-push` hook in `.githooks/` refuses to push a new commit that has no
signature (`make setup-local` enables the hooks).

Release Please acts as a GitHub App, so GitHub signs its commits
([setup](.github/WORKFLOWS.md#required-repository-secrets)). If a release pull
request still shows an unsigned commit, for example one created before the App
was set up, re-sign it just before merging; a later push to the target branch
can rewrite it:

```sh
git fetch origin
git switch -C release-please--branches--main origin/release-please--branches--main
git commit --amend --no-edit -S
git push --force-with-lease
```

## Local checks

```sh
make fmt
make vet
make test
make lint
make build
```

`make test` runs the store contract tests against SQLite only. To run the same suite against PostgreSQL, either use `make test-postgres` (starts a throwaway Docker container) or point the tests at your own server:

```sh
export MACHINARCHY_TEST_POSTGRES_URL='postgres://user:password@localhost:5432/postgres?sslmode=disable'
go test ./internal/store/... -count=1
```

`TestRestoreExercise` (backup then restore, ADR-046) also needs `pg_dump` and `pg_restore` (major version at least the server's) on `PATH` or in `MACHINARCHY_TEST_PG_BIN_DIR`; `make test-postgres` supplies them from its container, so it needs only Docker. Against your own server, use a database user that may create a database, for the PostgreSQL half. Each test creates and drops its own schema, so the database may be shared, but use a disposable server. Set `MACHINARCHY_REQUIRE_POSTGRES_TESTS=1` to fail instead of skip when the URL is missing. The URL must use the `postgres://` form. RabbitMQ tests (broker contract, `amqps`, agent end-to-end on `MACHINARCHY_BROKER_ENGINE=rabbitmq`) skip unless `MACHINARCHY_TEST_AMQP_URL` is set. Start a disposable broker with `docker run --rm -p 5672:5672 -p 15672:15672 -e RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS="-rabbit loopback_users []" rabbitmq:4-management`, then set `MACHINARCHY_TEST_AMQP_URL=amqp://guest:guest@127.0.0.1:5672/` and `MACHINARCHY_TEST_AMQP_MANAGEMENT_URL=http://127.0.0.1:15672` (each test then gets its own virtual host). `MACHINARCHY_REQUIRE_AMQP_TESTS=1` fails instead of skipping (ADR-065). GitHub Actions (`.github/workflows/ci.yml`) runs formatting, build, vet, and `go test -race` with PostgreSQL and RabbitMQ services on every pull request.

Every store method that records an intent (a user or API action that changes inventory, access, configuration or secrets) or an Operation's outcome must record an audit event in the same transaction, with a contract test in `internal/store/contract_test.go` that checks the event. System-driven progress (a reconcile's status, an Operation starting, target transitions, launches, capability dispatch) is not audited: each event takes the workspace's audit-chain lock (AUDIT/20 F20-05; see "audit records intents and outcomes" in the contract tests). Never put credentials or token hashes in event details.

`test/ha` checks the multi-replica design under failure: real binaries with two API replicas, two Control Managers, agents and a PostgreSQL container (with database delivery, and again through NATS and RabbitMQ), and scenarios that check both agent gateways share agent traffic, kill a Control Manager, restart PostgreSQL, partition the broker and run a short load profile. It needs Docker and takes about 30 minutes through `make test-ha`, so `go test ./...` skips it. CI runs all of it on pushes to `main`; a pull request runs only `make test-ha-short`, which kills a Control Manager during a run with database delivery (3 to 5 minutes). Run all of it before merging a change to leases, the dispatcher, the outbox, the agent gateway or shutdown:

```sh
MACHINARCHY_HA=1 go test -v -timeout 45m ./test/ha/
```

Set `MACHINARCHY_HA_LOG_DIR` to keep the process logs of a failed run.

`make test-ssh-reliability` makes 1,000 connections, 32 at once, with the application's own SSH client to a stock OpenSSH server in a container, and prints the share that worked and why the others failed. It needs Docker and takes under a minute once the image is built. It fails when fewer than 99 % work; CI runs it in the `real-hosts` job, and `go test ./...` skips it. Run it before and after a change to how connections are opened, on a computer that is not busy with other tests.

Install `golangci-lint` and the Swaggo CLI before using the corresponding targets. Do not commit credentials, local database files, generated binaries, or unreviewed generated API changes.

`make smoke` builds the binaries and drives the CLI against a fresh monolith (`scripts/smoke.sh`). `make checksums` builds release binaries and writes `bin/checksums.txt`; `scripts/release/checksums_test.sh` tests the script. `scripts/release/third-party-notices.sh` collects the licenses of all dependencies for releases and images; a dependency without a license file stops the build, and a file of others that you copy into the repository needs its license beside it (`LICENSE` in its folder, or `NAME.LICENSE`). After changing a route, run `make api-docs`; a test fails if the generated spec misses a registered route or differs from what the handler answers. `make api-compat` (needs `jq`) then says whether clients of the last release still work; CI runs it on every pull request. A removed route, parameter, field or status code, a new required one and a changed type fail; an addition passes. If the break is meant, which [ADR-101](docs/adr/ADR-101-stay-at-0x-after-stage-j.md) allows in a minor release, put `!` before the colon in the pull request title (`feat!: …`) and add a row to `docs/operator/upgrade-notes.md`.

## Comments

Write for someone who has not read the design documents.

- Say in plain words what the code does or why, first. A comment must make sense without opening anything else.
- Put ADR and AUDIT numbers after that, only as a pointer: "See ADR-074." Never use one in place of the explanation.
- Every package has a comment saying what it is for and, where a reader might assume otherwise, what it does not do (a test checks that one exists).
- Terms with a specific meaning are in the [glossary](docs/developer/glossary.md); use them as defined there.

## API and security guidelines

- Pass the request context into all downstream calls.
- Return stable, sanitized client errors; do not expose database, SSH, or credential details.
- Never serialize host passwords, private keys, passphrases, or encryption material.
- Require pinned SSH host-key fingerprints; do not add insecure host-key bypasses.
- Keep metrics labels bounded; do not use user IDs, hostnames, or other unbounded values as labels.
- Make background goroutines cancelable and ensure subscriptions, connections, and timers have a clear shutdown owner.
