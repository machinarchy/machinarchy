# GitHub Actions setup

## Required repository secrets

Releases act as a GitHub App: Release Please opens and updates release PRs and
publishes the tag and release, and `gh` edits the release and uploads its
assets. GitHub signs the commits an App makes through the API, and the branch
rules require verified signatures. No personal access token is used, and the
job-scoped `GITHUB_TOKEN` remains read-only.

1. Create a GitHub App in the organization, without a webhook, with repository
   permissions Contents, Issues and Pull requests: Read and write.
2. Install it on this repository.
3. Add the Actions secrets `RELEASE_APP_CLIENT_ID` (the App's client ID) and
   `RELEASE_APP_PRIVATE_KEY` (a private key generated for the App, whole PEM
   file).

Without both secrets the release job fails and no release pull request is
updated. Do not substitute `${{ github.token }}`: events it creates generally do
not trigger other workflow runs.

The production Docker pipeline uses `GITHUB_TOKEN` for GHCR. Ensure the
repository has `packages: write` permission available and, if the GHCR package
already exists, grant this repository Actions write access to that package.

## The agent repository

machinarchy imports the agent wire contract,
`github.com/machinarchy/machinarchy-agent/protocol`, as a tagged module version
(ADR-068), so builds, releases and images need no agent checkout. Only the jobs
that run or build the real agent (`test` for the end-to-end test, `ha` and
`images`) check out `<owner>/machinarchy-agent` to `machinarchy-agent/`
beside `machinarchy/`.

- Repository variable `MACHINARCHY_AGENT_REF` (optional): agent branch, tag or
  SHA those jobs use. Defaults to `main`.
- Secret `AGENT_REPO_TOKEN` (needed only if the agent repository is private):
  a fine-grained token with Contents: Read on `machinarchy-agent`.

## Workflow behavior

- `ci.yml` runs for pushes to `main`, `beta` and `alpha` and for pull requests:
  - `checks`: tidy, gofmt, vet, build, `make smoke`, and golangci-lint
    (v2.15.0, includes gosec rules).
  - `test`: `make coverage` (race detector, PostgreSQL contract suites,
    OpenAPI route coverage and the real agent end-to-end test, which must not
    skip) in three parallel shards, each with its own PostgreSQL and RabbitMQ:
    `service` (`internal/service`), `store` (`internal/store`,
    `internal/dispatch`) and `rest` (every other package, new ones included).
    The package lists are `SERVICE_SHARD_PACKAGES` and `STORE_SHARD_PACKAGES`
    in `ci.yml`; move packages there if one shard becomes much slower.
  - `coverage`: after all shards pass, joins their profiles into the
    `machinarchy-coverage` artifact and prints the total.
  - `security`: govulncheck v1.9.0 through `make vuln` (fails on called
    vulnerabilities unless a reviewed, unexpired entry in
    `scripts/security/govulncheck-allowlist.txt` accepts one with no fix; the
    list is empty) and a 15s run of each fuzz target. gosec runs inside
    golangci-lint (`make lint`, same rules), so there is no separate gosec
    step; `make gosec` stays for local use with a gosec built by the current
    Go.
  - `ha`: `make test-ha`, one job per delivery engine (`HA_ENGINES=database`,
    `nats`, `rabbitmq`), on pushes only, not on pull requests or the release
    commit. It gates releases: the release job needs it, so a push whose HA
    scenarios fail or are cancelled creates no release (about 25 minutes
    later than without it). On a release commit `ha` is skipped, which passes.
  - `real-hosts` (D12): `test/systemd/run.sh` and the root-executor end-to-end test
    (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`) against privileged systemd containers
    on the runner; it checks out `machinarchy-agent`. It runs once on SQLite and
    once on PostgreSQL 16 (the systemd script only on SQLite, it uses no
    database). Both legs gate `ci-gate` and releases. Containers share the runner's kernel and
    use a stock `sshd`, so they prove neither kernel behavior nor `sshd` hardening.
  - Release Please pull requests run the checks; merging one (a push whose
    commit is `chore(<branch>): release …`) skips them and only releases.
    This relies on required, up-to-date status checks. Tags trigger nothing.
  - `changes`: on a pull request that changes only files these jobs never use,
    `checks`, `test`, `coverage`, `security`, `images` and `real-hosts` are
    skipped. The list: `deployments/infra.docker-compose.yml`,
    `.github/workflows/release.yml`, `.github/workflows/template-docker.yml`,
    `CONTRIBUTING.md`, `AGENTS.md`, `.github/**/*.md`,
    `.github/ISSUE_TEMPLATE/`, `docs/adr/`, `docs/history/`,
    `docs/developer/`, `docs/product/` and `docs/operator/` except
    `runbook.md`. Any other file runs them all, as does a failed
    detection. Other pushes always run everything.
    A pull request that changes only web UI files (`web/` except Go files, and
    `docs/user/web-ui.md`, plus anything on the list) is `web_only`: `test`,
    `coverage`, `security` and `real-hosts` are skipped, and `docs`, `checks`
    (web tests, audit, build, lint) and `images` still run. Before adding a path to the list
    in `ci.yml`, check that no test or build step reads it; the link check
    reads all Markdown and has its own job.
  - `docs`: only on those pull requests, runs
    `go test ./docs/` (broken relative links and anchors, and pages that
    `docs/README.md` does not lead to). Otherwise `test` runs it.
  - `images`: runs beside `test`; builds the api, controlmanager, monolith,
    CLI and agent images; the monolith must turn healthy and exit 0 on `docker stop`.
  - On `main`, `beta` and `alpha`, after those checks and `ha` (or at once on a release merge): Release Please for that
    branch's channel (see "Release channels"), then one published, scanned and
    signed image per server process.
- Go caches: `checks`, `test` and `security` each keep the module and build
  caches under `go-v1-<job>-...` keys (`actions/cache`). Every push to `main`,
  `beta` or `alpha` saves them (for `test`, the `rest` shard does); pull
  requests, `coverage` and `ha` only restore, falling back to the
  newest older cache when `go.sum` changed. Raise `v1` in `ci.yml` to start
  clean, for example if the module cache has grown too large.
- `release.yml` is reusable and runs Release Please after the CI checks pass.
  `dry_run: true` skips Release Please and all release mutations.
- `template-docker.yml` always builds unless `[docker skip]` is present in the
  commit message or PR title. With `docker_push: false`, it does not push, scan,
  or sign. With `docker_push: true`, it pushes, scans by immutable digest, and
  signs that digest with Cosign keyless signing.

## Release channels

The branch you merge into decides what is released:

| Branch | Channel | Version example | GitHub Release | Docker tags |
|---|---|---|---|---|
| `main` | stable | `v1.3.0` | latest release | `1.3.0`, `1.3`, `latest`, `main` |
| `beta` | beta | `v1.3.0-beta.1`, `-beta.2` … | marked pre-release | `1.3.0-beta.1`, `beta` |
| `alpha` | alpha | `v1.3.0-alpha.1`, `-alpha.2` … | marked pre-release | `1.3.0-alpha.1`, `alpha` |

**How the suffix is added.** Release Please computes the next version from the
Conventional Commits on the branch (`feat:` → minor, `fix:` → patch, `!` or
`BREAKING CHANGE` → major, or minor while below 1.0). On `beta` and `alpha` its
`prerelease` versioning appends `-beta.N` / `-alpha.N`: the first release of
a new version ends in `.1`, and further releases of the same version raise only
`N`. The suffix is never typed by hand and never edited in a file.

**Flow of a change:**

1. Merge feature PRs (squash, Conventional Commit title) into `alpha`.
2. Release Please opens a PR "chore(alpha): release 1.3.0-alpha.1". Merging it
   creates the tag, a pre-release with the four CLI binaries, `checksums.txt`
   and provenance attestations, and the three server images.
3. To promote, merge `alpha` into `beta` with a merge commit (not squash, so
   the commit history Release Please reads stays intact), then `beta` into
   `main`. Each branch then makes its own release PR: `1.3.0-beta.1`, then
   `1.3.0`.
4. Fixes found in a beta are committed to `beta` and merged back to `alpha`.

**What stays separate per channel**, so that merging one branch into the next
never conflicts: `.github/release-please/config.<channel>.json`,
`manifest.<channel>.json` (the last released version) and the changelog
(`CHANGELOG.md` for stable, `CHANGELOG.beta.md`, `CHANGELOG.alpha.md`).

**Rules enforced by the workflows:**

- A pre-release never gets `latest` or a `major.minor` image tag, so installs
  that follow `latest` or `1.3` never receive one.
- The release job refuses a tag whose suffix does not match its branch (a
  `-beta.N` tag from `main`, or a stable tag from `alpha`).
- Pre-release notes start with a warning that the build is not for production.

**Using a pre-release:** download the asset from the pre-release page (the
CLI), or pull the exact tag (`ghcr.io/<owner>/machinarchy-monolith:1.3.0-beta.1`)
or the channel tag (`:beta`). Pin the exact tag anywhere that matters. Stored
data may change between alphas; the README already warns that databases may
need to be recreated during development.

**Set up once:** create the branches `beta` and `alpha` from `main`, protect
all three like `main` (one required, up-to-date check, `ci-gate`, which needs
`changes`, `docs`, `checks`, `test`, `coverage`, `security` and `images`; no
force pushes). Never
require a job that runs only on a push (`ha`, release, image publish, scan, sign)
or only on some pull requests: it would never report and block every pull
request. A job added to the pull request checks goes into `needs` of `ci-gate`.
Release merges rely on this check. The
`manifest.*.json` files record the last released version of that channel and
start empty: the first release of every channel is `0.0.1` (`initial-version`),
so the first tags are `v0.0.1-alpha.1`, `v0.0.1-beta.1` and `v0.0.1`. After
that the commit types decide (below 1.0, a breaking change raises the minor). Not yet exercised: the workflows have never run on
GitHub (AUDIT/10 Phase 10), so the first release of each channel should be
watched.

## Release Please expectations

Use Conventional Commit subjects (`feat:`, `fix:`, `perf:`, etc.) and squash
merge PRs with a Conventional Commit title. Release Please's Go strategy uses
the Go module and the repository changelog/release configuration. Do not run a
second tag-triggered release workflow alongside `release.yml`.

## Docker image verification

The image signing job uses GitHub OIDC. No long-lived Cosign private key is
required. Verify a published image against the identity of the calling
workflow, not the reusable workflow file; the expected certificate identity
should be reviewed against the actual workflow run before enforcement.

## Before the first release

- Release Please creates `CHANGELOG.md` (and the `.beta` / `.alpha` ones) with
  the first release PR; nothing needs to exist beforehand.
- Release builds are pure Go (`CGO_ENABLED=0`; the SQLite driver is
  `modernc.org/sqlite`) and set the version through
  `internal/platform/buildinfo` (`Version`, `Commit`, `BuildTime`).
- Every action is pinned by commit SHA (the tag is in a comment); Dependabot
  (`github-actions`) proposes bumps.
- Dependabot opens one pull request per ecosystem for minor and patch bumps,
  plus one for the OpenTelemetry modules. Major bumps and the agent protocol
  module come separately (`.github/dependabot.yml`).

## Local hooks

Enable the repository hooks once per clone:

```bash
git config core.hooksPath .githooks
```
