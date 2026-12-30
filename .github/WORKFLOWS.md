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

- `AGENT_REF` in `ci.yml` is the agent ref those jobs use. It is read from the
  repository variable `MACHINARCHY_AGENT_REF`, which the agent repository sets
  to the new tag (`vX.Y.Z`) after each stable release, so a new release needs no
  change here. A run without the variable uses the fallback tag in `ci.yml`.
- A new agent release can therefore turn a run red with no change here. The
  `test` job prints the ref and commit it checked out ("Report the agent
  checkout"). To go back, set the variable to the earlier tag. `ha` runs all its
  scenarios only after a merge.
- Secret `AGENT_REPO_TOKEN` (needed only if the agent repository is private):
  a fine-grained token with Contents: Read on `machinarchy-agent`.

## Workflow behavior

- `ci.yml` runs for pushes to `main` and for pull requests:
  - `checks`: tidy, gofmt, vet, build, `make lint-workflows`
    (actionlint and zizmor, `.github/zizmor.yml`), `make test-alerts` (the
    Prometheus rules, with promtool), `make build-cli-cross` (the
    CLI for every released platform), `make smoke`, and golangci-lint
    (v2.15.0, includes gosec rules).
  - `test`: `make coverage` (race detector, PostgreSQL contract suites,
    OpenAPI route coverage and the real agent end-to-end test, which must not
    skip) in three parallel shards, each with its own PostgreSQL and RabbitMQ:
    `service` (`internal/service`), `store` (`internal/store`,
    `internal/dispatch`) and `rest` (every other package, new ones included).
    The package lists are `SERVICE_SHARD_PACKAGES` and `STORE_SHARD_PACKAGES`
    in `ci.yml`; move packages there if one shard becomes much slower.
  - `cli-windows`: vets and tests only `./internal/cli/...` and
    `./cmd/machinarchy` on `windows-2025`, without the race detector. Nothing
    else of Machinarchy runs on Windows. It gates `ci-gate` and releases.
  - `coverage`: after all shards pass, joins their profiles into the
    `machinarchy-coverage` artifact and fails when the total is below
    `COVERAGE_FLOOR` in `ci.yml`. The floor is what CI measured on `main`,
    rounded down; raise it by hand when the coverage has grown. It gates
    `ci-gate` and releases.
  - `security`: govulncheck v1.9.0 through `make vuln` (fails on called
    vulnerabilities unless a reviewed, unexpired entry in
    `scripts/security/govulncheck-allowlist.txt` accepts one with no fix; the
    list is empty) and a short run of each fuzz target (5s on a pull request,
    15s on a push; the weekly run takes 60s). gosec runs inside
    golangci-lint (`make lint`, same rules), so there is no separate gosec
    step; `make gosec` stays for local use with a gosec built by the current
    Go.
  - `ha`: `make test-ha`, one job per delivery engine (`HA_ENGINES=database`,
    `nats`, `rabbitmq`), on pushes. It gates releases: the release job needs it, so a push whose HA
    scenarios fail or are cancelled creates no release. On a pull request it is
    one job, `make test-ha-short`: with delivery from the database, a Control
    Manager is killed during a detached SSH run and during a burst of agent
    commands (3 to 5 minutes, beside the longer jobs). It gates `ci-gate`.
  - `real-hosts` (D12): first `make test-ssh-reliability` (1,000 connections to a
    stock OpenSSH container, at least 99 % must work; SQLite leg only), then
    `test/systemd/run.sh` and the root-executor end-to-end test
    (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`) against privileged systemd containers
    on the runner; it checks out `machinarchy-agent`. It runs once on SQLite and
    once on PostgreSQL 16 (the systemd script only on SQLite, it uses no
    database). Both legs gate `ci-gate` and releases. Containers share the runner's kernel and
    use a stock `sshd`, so they prove neither kernel behavior nor `sshd` hardening.
    A pull request that changes only `web/`, `internal/cli/`, `cmd/machinarchy/`,
    Markdown or other files that cannot matter to a Host skips it; pushes, the
    release commit included, always run it.
  - A Release Please pull request changes only the changelog and the version
    manifest, so `changes` skips the checks on it. Merging it runs every check,
    `ha` included, on the release commit, and only then releases (about 25
    minutes). Tags trigger nothing.
  - `changes`: on a pull request that changes only files these jobs never use,
    `checks`, `test`, `cli-windows`, `coverage`, `security`, `ha`, `images` and
    `real-hosts` are skipped. The list: `deployments/infra.docker-compose.yml`,
    `CONTRIBUTING.md`, `AGENTS.md`, `.github/**/*.md`,
    `.github/ISSUE_TEMPLATE/`, `docs/adr/`, `docs/history/`,
    `docs/developer/`, `docs/product/`, `docs/operator/` except
    `runbook.md`, `docs/design/`, `docs/brand/` except `tokens.css`, and
    `site/` except its shell scripts. Any other file runs them all, as does a failed
    detection. Other pushes always run everything.
    A pull request that changes only web UI files (`web/` except Go files, and
    `docs/user/web-ui.md`, `docs/brand/tokens.css` and `site/*.sh`, plus
    anything on the list) is `web_only`: `test`,
    `cli-windows`, `coverage`, `security`, `ha` and `real-hosts` are skipped, and `docs`, `checks`
    (web tests, audit, build, lint) and `images` still run. Before adding a path to the list
    in `ci.yml`, check that no test or build step reads it; the link check
    reads all Markdown and has its own job.
  - `docs`: only on those pull requests, runs
    `go test ./docs/` (broken relative links and anchors, and pages that
    `docs/README.md` does not lead to). Otherwise `test` runs it.
  - `site`: on a pull request that changes `site/`, `web/`, `docs/brand/`,
    `ci.yml` or `site.yml`, builds the website and the demo. It gates `ci-gate`.
    On `main`, `site.yml` does it (see "The website").
  - `api-compat`: on every pull request, `make api-compat` compares
    `docs/api/swagger.json` with the last release. A removed route, parameter,
    field or status code fails unless the pull request title has `!` before the
    colon (`feat!: …`). The title is read when the job runs: after changing it,
    run the failed job again. The tool is `OASDIFF_VERSION` in `mk/checks.mk`;
    raise it by hand.
  - `images`: runs beside `test`; builds the api, controlmanager, monolith,
    CLI and agent images; the monolith must turn healthy and exit 0 on `docker stop`.
  - On `main`, after those checks and `ha`: `release.yml` (see "Releases").
- Go caches: `checks`, `test` and `security` each keep the module and build
  caches under `go-v1-<job>-...` keys (`actions/cache`). Every push to `main`
  saves them (for `test`, the `rest` shard does); pull
  requests, `coverage`, `ha` and `real-hosts` only restore (the last two use
  `test`'s), falling back to the
  newest older cache when `go.sum` changed. Raise `v1` in `ci.yml` to start
  clean, for example if the module cache has grown too large.
- `release.yml` is reusable and runs after the CI checks pass, in these jobs:
  - `prepare`: finds the merged release pull request labelled
    `autorelease: pending`. It stops the run if that pull request's merge commit
    is not the commit the run tested. Otherwise, when this commit is a release,
    it builds, checksums and attests the six CLI binaries, and collects the
    license files that ship with them.
  - `images` (only when this commit is a release): builds, scans and signs one
    image per server process through `template-docker.yml`. One that fails does
    not stop the other two, but it stops the release.
  - `tag-images`: when all three are signed, adds the version tags and `latest`.
  - `release`: Release Please opens or updates the release pull request, or
    creates the tag and the GitHub Release. It creates them only when `prepare`
    found the release on this commit and the images are tagged, so a release pull request merged while an
    earlier run is still going is left to its own run.
  - `publish-assets`: edits the release notes and uploads the binaries and license files.

  `dry_run: true` skips Release Please and all release mutations.
- `template-docker.yml` always builds unless `[docker skip]` is in the title of
  the pull request; a commit message cannot skip it. No pull request job calls it
  today. With `docker_push: false`, it does not push, scan,
  sign or tag. With `docker_push: true`, it pushes by digest without a tag, scans
  that digest, signs it with Cosign keyless signing, and only then adds the tag
  `sha-<commit>`. An image with a finding stays untagged in the registry.

## The weekly security run

`weekly.yml` runs on Mondays (and by hand, "Run workflow"): `make vuln` on
`main`, 60s of each fuzz target (`make fuzz`), and Trivy on the `latest` api, controlmanager and monolith images
(critical and high). A failure opens an issue titled "Weekly security run
failed", or comments on the open one; watch the repository's issues to get it,
and close it once fixed.

## The website

On a pull request, the job `site` of `ci.yml` builds the website and the demo of
the web UI (`site/README.md`). On `main`, `site.yml` builds them and puts them on
GitHub Pages; keep the build steps of the two the same. An owner turns that on once: Settings → Pages → Source:
**GitHub Actions**. Until then the run ends green with a notice, and nothing is
deployed. A pull request that changes only `site/` skips the Go jobs of `ci.yml`;
a change to one of its shell scripts still runs `checks`, for shellcheck.

## Old branches

A merged pull request removes its own branch. `cleanup-branches.yml` runs on
Mondays for what is left: it deletes branches that are older than 14 days and
whose work is already in `main`. It keeps `main`, branches with an open pull
request and branches a ruleset protects, and only lists unmerged ones. "Run
workflow" lists without deleting unless `apply` is ticked. Locally:
`scripts/dev/cleanup-branches.sh machinarchy/machinarchy`.

## Releases

A merge into `main` is what gets released: `v1.3.0`, marked as the latest
release, with the image tags `1.3.0`, `1.3`, `latest` and `main`. Release Please
computes the version from the Conventional Commits (`feat:` → minor, `fix:` →
patch, `!` or `BREAKING CHANGE` → major, or minor while below 1.0).

The alpha and beta pre-release channels were removed until someone needs them;
to bring them back, revert the commit "ci: remove the alpha and beta release
channels" and create both branches from `main`.

**Set up once:** protect `main` (one required, up-to-date check, `ci-gate`,
which needs `changes`, `docs`, `site`, `api-compat`, `checks`, `test`, `cli-windows`,
`coverage`, `security`, `ha`, `images` and `real-hosts`; no force pushes). Never require a job that runs only
on a push (release, image publish, scan, sign) or only on some pull
requests: it would never report and block every pull request. A job added to the
pull request checks goes into `needs` of `ci-gate`. Release merges rely on this
check.

`.github/release-please/manifest.stable.json` records the last released
version; Release Please writes it.

## A release that failed

Merging a release pull request can end without a release. The pull request then
keeps its label `autorelease: pending`. The tag and the GitHub Release come last:
an image that cannot be built, scanned or signed leaves neither, and no `latest`.
If only the job `release` fails, the images already have their tags, `latest`
too; re-run it soon.

- **The failure was not in the code** (a flaky test, a registry outage): use
  "Re-run failed jobs" on the run of the release commit.
- **The code is broken**, or a scan found something that needs a change: merge the fix. The run of the fix then stops in
  `prepare`, because Release Please would tag the broken commit. Replace the
  label of the broken release pull request with `autorelease: tagged` and re-run
  the failed job. That version is never published; Release Please proposes the
  next one. This has not been tried yet: check the version and the changelog of
  that next release pull request before merging it.

Do not push to the branch between merging a release pull request and the end of
its run: the later run stops in `prepare`, and if the release run is replaced in
the queue, re-run it.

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

## Builds and dependencies

- Release builds are pure Go (`CGO_ENABLED=0`; the SQLite driver is
  `modernc.org/sqlite`) and set the version through
  `internal/platform/buildinfo` (`Version`, `Commit`, `BuildTime`).
- Every action is pinned by commit SHA (the tag is in a comment); Dependabot
  (`github-actions`) proposes bumps.
- The service images in `ci.yml` (PostgreSQL, RabbitMQ) are pinned by digest.
  Dependabot does not read them, so raise them by hand, PostgreSQL in both
  places: `docker buildx imagetools inspect postgres:16-alpine` prints the digest.
- Dependabot opens one pull request per ecosystem for minor and patch bumps,
  plus one for the OpenTelemetry modules. Major bumps and the agent protocol
  module come separately (`.github/dependabot.yml`).

## Local hooks

Enable the repository hooks once per clone:

```bash
git config core.hooksPath .githooks
```
