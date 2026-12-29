# Backup, upgrades and objectives

Keys, backup and restore, upgrades, and recovery and service objectives.

## Key management

Everything sensitive at rest is sealed the same way: each value has its own
data key, and the **key provider** (`MACHINARCHY_KMS_PROVIDER`, the root of
trust) wraps that data key under a named root key. Covered:

| Data | Where |
|---|---|
| Secrets (SSH keys, passwords) | Secret Store |
| The agent-gateway signing key | Secret Store (system secret) |
| Operation specs, per-host output, live progress of detached runs | `operations`, `operation_targets` |
| Schedules, workflows and run templates | `schedules`, `workflow_versions`, `run_template_revisions` |
| Import files, the last 10 of each import | `import_numbers` |
| The text of every configuration version | `configuration_revisions` |
| Signed catalogs for local convergence, and those that wait for their agent | `config_catalogs`, `agent_result_acks` |

Every value records its key ID (`local:<id>`) and is bound to its row
(AAD), so a value copied to another row does not decrypt. Operation data
without a key ID is refused. No release has written it; if a database from a
development build holds some, the server logs how many values at startup, and
reading them or rewrapping the key fails. Run the rewrap on release 0.37 before
upgrading to keep them.

**Built-in provider (`local`, default).** Root keys are derived from
`MACHINARCHY_ENCRYPTION_SECRET[_FILE]` under `MACHINARCHY_ENCRYPTION_KEY_ID`.
Earlier secrets go in the keyring file (`MACHINARCHY_ENCRYPTION_KEYRING_FILE`,
JSON `{"<old key ID>": "<old secret>"}`, `0600`). Prefer the `_FILE` form:
environment variables are visible in `docker inspect` and process listings.

### Rotating the root key (drill)

Only data keys are rewrapped; the data itself is not re-encrypted. The one
exception is a secret stored before secrets were scoped to a workspace: the
rewrap also re-encrypts it, so that its workspace is part of its AAD.

An older release cannot open a secret written or rewrapped by this one. Upgrade
all replicas together, and rewrap only once all of them are upgraded.

1. Write the current secret into the keyring under its key ID, e.g.
   `{"bootstrap-v1": "<current secret>"}`.
2. Set a new `MACHINARCHY_ENCRYPTION_SECRET[_FILE]` and a new
   `MACHINARCHY_ENCRYPTION_KEY_ID` (e.g. `v2`); restart every replica.
   New values use `local:v2`; old ones still open through the keyring.
3. Rewrap until done (owner session):
   `machinarchy secret rewrap --old-key-id bootstrap-v1` and repeat while the
   result has `"done": false`. It covers secrets and Operation data
   (`operationData.remaining`), configurations and catalogs among it.
4. Remove the old entry from the keyring and restart.
5. Keep the old secret until your **database backup retention** has passed:
   older backups hold data keys wrapped by it.

If step 3 answers 503, a value did not open with any configured key: keep the
keyring entry and check that the secrets in it are the ones that were in use.

### Switching to an external KMS (future)

Optional providers (Vault, AWS, GCP, Azure) plug into the same interface and
pass the same contract suite (`internal/secrets/providertest`). Switching is
the same drill with two providers configured at once: the new one current,
the old one previous; rewrap until done; then remove the old one. Their key
IDs name the provider (`vault:…`), so both can be configured together.

## Backup and restore

What must be backed up, and what cannot be recovered without it:

| Item | Where | Backed up how |
|---|---|---|
| Database (hosts, users, Operations, audit, secret ciphertext, outbox) | SQLite file or PostgreSQL database | Below. The authoritative copy. |
| Encryption key set (`MACHINARCHY_ENCRYPTION_SECRET[_FILE]`, key ID, keyring file) | Your secret manager or file | **Separately** from the database, under separate access (ADR-046). A database backup without the matching keys cannot decrypt stored credentials; a backup that holds both defeats the separation. |
| Controller signing key, agent gateway keys | Secret Store (in the database) | With the database; agents pin the public key. |
| Audit archives and anchor sink | Where `audit export` and the anchor sink wrote them | Already off-database; keep them past the database backup retention. |
| NATS/RabbitMQ state | Broker | Not backed up. The broker carries notifications; the outbox in the database is the source of truth and is replayed. |

**SQLite.** Never copy the `.db` file while the server runs: committed data can still be in the `-wal` file. Take a consistent copy with SQLite itself, on a host that has the `sqlite3` CLI and the file (the distroless image has none; use a sidecar or the volume's host):

```sh
sqlite3 /data/machinarchy.db "VACUUM INTO '/backups/machinarchy-$(date -u +%Y%m%dT%H%M%SZ).db'"
chmod 600 /backups/machinarchy-*.db
```

It reads one snapshot, applies the WAL, and is safe with the server running. Restore by stopping the controller, placing the copy at the configured path (mode `0600`, directory `0700`; the store refuses looser permissions), and starting it.

**Scheduled SQLite backup.** Put the commands in a script, then run it from a systemd timer or from cron. Paths, the retention of 14 days and the `machinarchy` user are examples: change them to your setup, and keep the backup directory on a different disk or ship it elsewhere.

```sh
#!/bin/sh
# /usr/local/bin/machinarchy-backup
set -eu
umask 077
dest=/backups
sqlite3 /data/machinarchy.db "VACUUM INTO '$dest/machinarchy-$(date -u +%Y%m%dT%H%M%SZ).db'"
find "$dest" -name 'machinarchy-*.db' -mtime +14 -delete
```

```ini
# /etc/systemd/system/machinarchy-backup.service
[Unit]
Description=Machinarchy SQLite backup

[Service]
Type=oneshot
User=machinarchy
ExecStart=/usr/local/bin/machinarchy-backup
```

```ini
# /etc/systemd/system/machinarchy-backup.timer
[Unit]
Description=Daily Machinarchy SQLite backup

[Timer]
OnCalendar=*-*-* 02:30:00
RandomizedDelaySec=10min
Persistent=true

[Install]
WantedBy=timers.target
```

Enable it with `systemctl enable --now machinarchy-backup.timer`, and read the result with `systemctl status machinarchy-backup.service`. Without systemd, the same script runs from cron (`30 2 * * * machinarchy /usr/local/bin/machinarchy-backup`, as a line in `/etc/cron.d/machinarchy-backup`). Neither one tells you when a backup fails: alert on the age of the newest file (see "Recovery objectives").

**Backups from before configurations were encrypted** (made by a release up to 0.61.0) hold the text of every configuration readable, and stay so. Keep them as you would the texts themselves, and delete them when their retention ends. On PostgreSQL, WAL archives and replicas of that time hold them too, and the old rows stay in the table files until the next vacuum has run and their space was used again (`VACUUM FULL configuration_revisions, config_catalogs, agent_result_acks` removes them at once; it locks these tables).

**Test a restore once a month.** A backup you have never restored is a guess. Each month, restore the newest copy on a spare machine or into a scratch directory, start a throwaway controller on it with the same key set, and run the "After any restore" list below. Record the date, the backup age, the time it took and the audit head. This is the same drill as the "Restore exercise" below, on your real data; the service objectives table alerts on a drill older than 90 days.

**PostgreSQL.** Either logical dumps (`pg_dump --format=custom`; restore with `pg_restore` into an empty database) or, for a lower RPO, base backups with WAL archiving ([point-in-time recovery](#point-in-time-recovery)) as your platform provides. The `pg_dump` major version must be at least the server's. Stop every controller replica before restoring so no old process writes to the restored database, then start one and check readiness before starting the rest.

**After any restore**, run through this list (it is what `TestRestoreExercise` automates):

1. The process starts: the schema is accepted (a database the build cannot run, such as one from an incompatible schema, is refused at startup; see "Upgrades and schema").
2. `machinarchy audit verify` is valid and its `headHash` and event count match what you recorded, or an off-database anchor and `audit export` archive. Events written after the backup are gone; the anchor shows how many.
3. A stored secret resolves: run `machinarchy hosts check NAME` for a host that uses a stored credential. A `decrypt` error means the key set does not match the backup (see "Rotating the root key" and the runbook).
4. Undelivered outbox events are delivered again (they are claimable by the Control Manager), and delivered ones are not repeated. The next periodic host resync repairs anything else.
5. Operations that were running at backup time have lost their leases: they end `Interrupted`, and detached targets are polled again once leases expire (2 minutes at most; see [high availability](deploy.md#high-availability)). The commands may have run.

**Restore exercise.** `go test -run TestRestoreExercise -v ./internal/store/` takes a backup with the procedure above (SQLite `VACUUM INTO`; PostgreSQL `pg_dump --format=custom` and `pg_restore` into an empty database), restores it, and checks items 1 to 4 on a database with audit events, a canary secret and a mix of delivered and pending outbox events. It also proves that opening the restored copy with a different key does not decrypt the canary. Run it against PostgreSQL with `make test-postgres` (needs only Docker; the tools run inside the container), or with `MACHINARCHY_TEST_POSTGRES_URL` set and `pg_dump`/`pg_restore` on `PATH` (or `MACHINARCHY_TEST_PG_BIN_DIR`); whether CI has `pg_dump` is not verified, so the PostgreSQL half skips there unless `MACHINARCHY_REQUIRE_POSTGRES_TESTS` makes the missing tool a failure. Repeat the exercise by hand on a copy of production data before relying on a backup, and after every major version upgrade; record the date, the backup age, the elapsed time and the audit head.

### Recovery objectives

These are targets the design supports, not guarantees from the product: the backup schedule is yours.

| Mode | RPO (data lost) | RTO (time to serve again) |
|---|---|---|
| SQLite, one process | The backup interval (nothing is streamed). Daily is a common choice; hourly if the audit trail matters. | Minutes: copy the file back and start. The exercise restores a small database in under a second; time grows with file size and copy speed. |
| PostgreSQL, scheduled dumps | The dump interval. | Dump size and restore speed, plus up to 2 minutes for leases to expire. |
| PostgreSQL with PITR | At most `archive_timeout` plus the time to copy one WAL segment. Measured once with 60 s: the last 11 s were lost ([below](#point-in-time-recovery)). | Base-backup restore and WAL replay time, plus the lease wait. Measured once: 47 s until the server was ready, with a 1,089 MiB base backup and 139 WAL segments (2.2 GiB). |
| Key set | None may be lost: losing it makes stored credentials unrecoverable. | Immediate from the secret manager; re-enter SSH credentials (`access rotate`) if truly lost. |

Alert on backup age and on the age of the last restore exercise; the application does not know when you take a backup. A rule for the backup age is in [observability](observability.md#alerts).

### Measured backup and restore times

`MACHINARCHY_RESTORE_HOSTS=500 go test -count=1 -timeout 90m -run TestRestoreExercise -v ./internal/store/` runs the restore exercise on a large dataset and logs the timings; set the PostgreSQL variables above for that half.

The 500 hosts follow the scale profile decided on 2026-12-09 (`docs/product/product-vision.md`, decision D6); the history below is an assumption. The dataset is 7,300 Operations (20 a day for a year) of 50 targets with 4 KiB of random output each, 200,502 audit events and 375,000 package rows (750 per host). Not included: fact history, groups, schedules and approvals.

Measured 2026-12-03, one run per engine, on an Intel i7-9750H laptop (12 threads, 16 GiB), macOS 26.7.3, Go 1.27.4. SQLite was on the local disk. PostgreSQL 16.16 ran in a Docker 29.9.3 container (3 CPUs, 6 GB, default settings), with `pg_dump` and `pg_restore` run inside it. All post-restore checks of the exercise passed.

| Step | SQLite | PostgreSQL |
|---|---|---|
| Database size | 1,772 MiB | 2,240 MiB (tables with indexes) |
| Backup size | 1,761 MiB | 1,109 MiB (custom format) |
| Backup | 28 s (`VACUUM INTO`) | 77 s (`pg_dump`) |
| Restore | 3.4 s (file copy, same disk) | 39 s (`pg_restore`, one job, empty database) |
| Open the restored database | under 0.1 s | under 0.1 s |
| `audit verify` (check 2) | 1.3 s | 1.7 s |

What this means for the objectives above:

- **RTO** at this size: the restore, process start and the checks, plus up to 2 minutes for leases to expire. The database part took seconds on SQLite and under a minute on PostgreSQL. Fetching the backup from where it is stored, deciding to restore and moving the key set are not included and are likely to dominate.
- **RPO** with dumps or copies: the backup interval plus the time one backup takes, because a backup holds the data as of its start. An interval shorter than a few minutes is not worthwhile at this size; use PITR instead.

Not measured in this run: a managed or remote PostgreSQL, network or object-storage transfer, backups while the server is writing, cold file cache, parallel `pg_restore`, and more than 500 hosts.

### Point-in-time recovery

With a base backup and an archive of the WAL, PostgreSQL can go back to any moment since that backup: to just before a mistake, or to the last archived change when the database is lost. A managed PostgreSQL does this for you; ask it for the moment. On your own server:

1. **Archive all the time.** Set `archive_mode = on`, an `archive_command` that copies `%p` to another machine and fails when it did not, and `archive_timeout = 60`. Without the last one a quiet server archives a segment only when its 16 MiB are full, which can take hours. Alert when `last_failed_time` in `pg_stat_archiver` is newer than `last_archived_time`.
2. **Take a base backup** at intervals, with `pg_basebackup -X stream`; the server keeps running. More WAL since the last one means a longer recovery.
3. **To recover:** stop every controller. Put the base backup into the empty data directory of a new server, create the file `recovery.signal` there, set `restore_command`, and for a moment in the past also `recovery_target_time` (with its time zone) and `recovery_target_action = 'promote'`. Let the new server archive to another place than the old one. Start it, and wait until `SELECT pg_is_in_recovery()` answers `f`.
4. Start one controller and go through "After any restore" above.

**Exercise.** `make build-monolith && bash scripts/db/pitr-exercise.sh` does all this in throwaway containers (needs Docker). A server writes while the base backup is taken; then somebody makes a mistake, and the database is lost. The script recovers to the moment before the mistake and checks that every change until then is there and none after it, that the last audit hash is the same, that a server starts on it and writes, and that `audit verify` is valid. Then it recovers to the end of the archive and counts what is lost. It does not try a stored secret or work in progress; the restore exercise above has the secret.

Measured 2026-12-25, one run, on the laptop above (macOS 26.7.3, Go 1.27.5) with other tests running beside it. PostgreSQL 16.16 ran in a Docker container (3 CPUs, 6 GB, default settings apart from archiving), with the archive on another volume of the same disk. `PITR_FILL_MB=1000 PITR_ARCHIVE_TIMEOUT=60`: random data of 1,000 MiB was written before the base backup and again after it.

| Step | To the moment before the mistake | To the end of the archive |
|---|---|---|
| Base backup, while the server writes | 6.5 s, 1,089 MiB; 59 changes were written meanwhile | the same |
| Copy the base backup back | 8.2 s | 5.8 s |
| Start and replay the WAL | 35.8 s | 35.8 s |
| All until the server is ready | 47.0 s | 42.8 s |
| `audit verify` | 0.4 s, 233 events | 0.3 s, 1,375 events |
| Lost | nothing from before the moment | 51 of 1,421 confirmed changes: the last 11.0 s |

How much is lost depends on when the last segment was archived: with 60 s, up to about a minute. Not measured: an archive on another machine or in object storage, a managed PostgreSQL, days of WAL, and a real workload (most of the WAL here was bulk data).

## Upgrades and schema

The schema is a baseline (`000017_baseline.up.sql`) followed by numbered
migrations, one set per dialect (`internal/store/migrations`), applied at
startup (ADR-055). A database at version 17 or later is upgraded in place. One
at an earlier version, which includes every database from release 0.7.0 or
earlier, is refused (`ErrIncompatibleSchema`) and must be recreated (delete the
SQLite file, or drop and recreate the PostgreSQL database). There is no
downgrade: a build refuses a database that records a migration it does not
ship. Back up before any upgrade, and stop all old replicas before starting the
new build. Breaking changes by release are in [upgrade notes](upgrade-notes.md).

Migrations run at startup within `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT`
(10 minutes by default), separately from `MACHINARCHY_DATABASE_CONNECT_TIMEOUT`.

On PostgreSQL a migration waits at most 10 seconds for each lock, because
requests for the same table queue behind it. If something else holds the table
longer (an old server that still runs, a backup, an open transaction), the
start stops with `migration N waited 10s for a lock`. Nothing of that migration
is kept; the ones before it are. Stop every other server, end the long
transaction (`SELECT pid, state, xact_start, query FROM pg_stat_activity ORDER
BY xact_start` shows it), and start again: it goes on with migration N. Waiting
for another server that is migrating has no such limit, only
`MACHINARCHY_DATABASE_MIGRATION_TIMEOUT`.

Some future migrations will rewrite tables on SQLite, which cannot change a
CHECK constraint in place; those take time proportional to the stored output
(an 834 MB database took 3 minutes on a laptop in a test). Raise the timeout
for larger databases. PostgreSQL changes constraints in place.

`managed_host_labels` is an indexed copy of every host's labels that label
selectors query. The API still returns labels from `managed_hosts`; both are
written in one transaction.

**Selectors at scale.** Label requirements (`tier=web`, `role in (a,b)`,
`tier!=legacy`, `canary`, `!canary`) run in the database, so neither a host
listing nor a preview scans the inventory, and an inventory over 10,000 hosts
no longer makes previews fail. Built-in fields and wildcards are checked on
the candidates. A selector with no label requirement (`name=web-*`) still
reads the whole inventory: 1.3 s on SQLite and 1.9 s on PostgreSQL for 50,000
hosts on a laptop, within the 25 s request deadline. A preview may match at
most 10,000 hosts.

`facts.` requirements are checked on the candidates like built-in fields, with
one facts read per page of 500 hosts. A selector with only `facts.` or built-in
requirements therefore reads the whole inventory; add a label requirement to
narrow it. This path has not been benchmarked.

**Host groups.** A rule or list that names groups reads the workspace's group
definitions once. A preview then runs one query per distinct selector the
groups reach (at most 20), or, if any of them has no label requirement, one
pass over the inventory that checks all of them. A preview reaching 20 distinct
selectors over 10,000 hosts took about 53 ms on SQLite and 82 ms on PostgreSQL
16 with label selectors (500 hosts matched), and 136 ms and 187 ms with name
wildcards (2,000 matched) (2026-12-03, i7-9750H, local Docker,
`BenchmarkGroupSelectors`). Facts and package selectors inside groups were not
benchmarked. A Host list filtered by a group with several selectors reads pages
of the inventory until the requested page is full, like a selector without
labels.

## Disk space after old work is deleted

Finished work is deleted [after a set age](execution.md#how-long-finished-work-is-kept). The space is used again, so the database stops growing, but it does not shrink by itself:

- **PostgreSQL:** autovacuum frees the space for new rows. Nothing to do.
- **SQLite:** the file keeps its size and reuses its free pages. To make it smaller, stop the server, make a backup, and run `sqlite3 /path/to/machinarchy.db 'VACUUM;'`. It locks the database and needs as much free disk again as the file is large, so the server does not do it after deleting. It rewrites the file by itself only once, at the first start after the upgrade that encrypts configurations ([upgrade notes](upgrade-notes.md)).

A backup still holds what was deleted after it was made.

## Service objectives

Starting points for a runbook; adjust to your fleet. Measurements are from one laptop, SQLite and PostgreSQL, a fake connector (`test/bench`), so they bound control-plane overhead only, not SSH or agent latency. See "100-host baseline on PostgreSQL"; for figures that include SSH and an agent (local containers), see "SSH and agent baseline on local containers".

With the [Prometheus rules](observability.md#alerts) loaded, the third column is measured all the time. Read a share over 30 days, or as long as your Prometheus keeps its data.

| Objective | Target | How it is measured | Alert |
|---|---|---|---|
| API available | Ready 99.5% of the time | `avg_over_time(machinarchy:api_ready:bool[30d])`. Asked once a minute over the last 2 minutes, so an outage under 2 minutes may be missed. It needs something that asks `/healthz/ready`, as the image does | `MachinarchyNotReady`, `MachinarchyNotScraped` |
| API requests succeed | Under 1% answer 5xx | `machinarchy:api_failed_requests:ratio_rate5m` | `MachinarchyRequestsFailing` |
| API read latency | p95 under 250 ms for list and show | `machinarchy:api_read_seconds:p95_10m` by `route`, without the event streams (a 100-host list took 1.4 ms on SQLite and 3.7 ms on PostgreSQL in the benchmark) | `MachinarchyReadsSlow` |
| Control Manager keeps up | `queue_depth` under 1000 and p95 queue wait under its bound for 10 minutes | `machinarchy_controlmanager_queue_depth`, `machinarchy:queue_wait_seconds:p95_10m` by `controller` | `MachinarchyQueueDeep`, `MachinarchyQueueWaitLong` |
| Operations start | A queued run starts within 5 seconds | `avg_over_time(machinarchy:runs_start_in_time:bool[30d])`: the share of time in which no run had waited longer. The worker scans every 500 ms; the benchmark's 100-target run was dominated by that tick | `MachinarchyRunsNotStarting`, after 10 minutes, because a run also waits when all slots are busy |
| Host drift repaired | Within 1.5 x `controlManager.resyncSeconds` | No metric shows it. The HA suite checks it; see [high availability](deploy.md#high-availability) | None |
| Audit anchored | Anchor lag under twice the interval | `machinarchy_audit_anchor_lag_seconds` | `MachinarchyAuditAnchorLate` |
| Backups | Newest backup younger than the RPO; newest restore exercise under 90 days | Your backup system | [Examples](observability.md#alerts) |

### 100-host baseline on PostgreSQL

`MACHINARCHY_TEST_POSTGRES_URL=postgres://… go test -run '^$' -bench Fleet100 -benchtime 30x ./test/bench/` runs the 100-host benchmark on a disposable PostgreSQL server (each fleet in its own schema; without the variable it runs on SQLite). Measured 2026-12-02 on an Intel i7-9750H laptop (12 threads), macOS, Go 1.27.4, PostgreSQL 16.16 in a local Docker container (default settings, loopback, pool of 8), fake connector with no network time, one run on one machine. The two runs below are the full set of PostgreSQL runs; 0 errors in either (the benchmark fails on any error). Latencies are milliseconds, p50 / p95.

| Scenario (100 hosts) | PostgreSQL run 1 | PostgreSQL run 2 | SQLite (5 runs, 2026-12-02) |
|---|---|---|---|
| Bulk import | 455 / 841 | 472 / 597 | 83 / 100 |
| List by selector | 3.8 / 4.4 | 3.6 / 4.1 | 1.5 / 1.8 |
| Host check, 10 at a time (per check) | 0.9 / 1.6 | 1.0 / 1.6 | 0.5 / 1.9 |
| Operation on 100 targets, end to end | 912 / 1143 | 504 / 1006 | 510 / 602 |

The import and operation numbers vary between runs (the operation includes the 500 ms worker tick). Import is about five times slower on PostgreSQL because each statement is a network round trip, still under one second for 100 hosts. Not measured: a remote or managed PostgreSQL (network latency adds to every statement), replicas, or fleets above 100 hosts.

### 500-host profile on PostgreSQL

Decision D6 sets the scale profile at about 500 hosts, drift-checked every 15 minutes. `-bench 'Fleet(100|500)'` runs both sizes. Measured 2026-12-14 on the same laptop (Go 1.27.5, PostgreSQL in a local Docker container, fake connector with no network time, `-benchtime 10x`, one run). Latencies are milliseconds, p50 / p95.

| Scenario | 100 hosts | 500 hosts |
|---|---|---|
| Bulk import (100 hosts per batch) | 1011 / 1277 | 5471 / 6629 |
| List by selector | 7.4 / 10.2 | 31.9 / 36.2 |
| Host check, 10 at a time (per check) | 1.3 / 2.7 | 1.5 / 3.0 |
| Command on every host, one Operation per shard | 1981 / 2197 | 4725 / 5400 |

The 100-host figures in this run are higher than the 2026-12-02 baseline above, so compare the two columns with each other rather than with the older table.

Drift-check timing is measured on the HA topology: `MACHINARCHY_HA=1 MACHINARCHY_HA_SCALE=500 go test -v -count=1 -timeout 30m -run '^TestScaleDrift$' ./test/ha/`. All 500 hosts had their first complete drift check 1 min 30 s after being assigned (limit: 15 minutes). SSH sessions are real, but every host is the same machine behind a stand-in executor that reports each item compliant, so this measures the control plane and not the work done on a host.

The same benchmark on SQLite (same laptop and date, `-bench Fleet500 -benchtime 10x`, one run), p50 / p95 in milliseconds: bulk import 802 / 1020, list by selector 11.6 / 12.2, host check 0.8 / 3.1, command on every host 2009 / 2380.

### Product measures: baselines and targets

The measures of [vision §8](../product/product-vision.md#8-measures). Baselines were taken on 2026-12-14 on one laptop with local containers, so they are not figures from real hosts or networks. Targets apply to the D6 profile (about 500 hosts, drift-checked every 15 minutes).

| Measure | Baseline | Target |
|---|---|---|
| Time from install to the first managed host | 4.0 s, 1.5 s and 1.5 s from starting an already built monolith on an empty database to one SSH host `Ready`, scripted. Download, install, production configuration and an operator typing are **not measured** | An operator following the [user guide](../user/README.md) has a `Ready` host within 15 minutes |
| Repeat applies that report no change | 4 of 4 hosts compliant on a second plan after a rollout (2 over SSH, 2 through agents, one `file` item each; `test/e2e`, SQLite) | 100% for an unchanged host and revision |
| Time to detect drift | All 500 hosts had a first check in 1 min 30 s. At a 15 min interval the longest gap between checks was 15 min 49 s in the 2 h soak (24 checks) and 15 min 54 s in a 35 min run | A change on a host is reported within 16 minutes, and every scheduled check is complete. One earlier 35 min run had a plan with 199 of 200 hosts compliant; the cause is unknown and it has not recurred |
| Time to understand a failed Operation with `explain` | **Not measured**: it needs operators. `explain` takes a host or an item, not an Operation | An operator names the failed item and its reason within 5 minutes, using `explain` |
| Disruptive changes made with plan, limits and gates | **No production data.** By design a configuration apply is always of a plan; a rollout with limits and health gates is optional, and commands have a preview but no plan or gate | 100% of configuration applies from a plan; every apply to more than one host in production as a rollout with a failure threshold |
| Tested host count and concurrency | PostgreSQL: 500 hosts, in the benchmark and in a 2 h soak with 2 API and 2 Control Manager replicas (7179 Operations succeeded, 0 did not). SQLite: 500 hosts in the benchmark only; no timed drift check or soak. Load profile (`test/ha`, 9 hosts): 81 Operations per minute, none failed | 500 hosts drift-checked within 15 minutes on PostgreSQL, goroutines and memory flat over 2 h. SQLite stays single-node, with the 500-host benchmark passing |
| Agent reconnect and result recovery after outages | 2 h soak: 11 agent reconnects, no failed Operation. `test/ha` with database delivery: after a Control Manager was killed, a detached SSH run succeeded on 6 of 6 targets about 2 min later, and an attached run ended `Interrupted` (`dispatch_lost`) on all 4 targets. Hosts created during a burst were all reconciled 4 min after a `SIGTERM` of one Control Manager and 10 s after a `SIGKILL` | No Operation fails because an agent reconnects. After a replica is lost, detached and agent work finishes, and attached work is reported `Interrupted` and never replayed, within 3 minutes |

The 2 h soak (`MACHINARCHY_HA_SOAK_HOSTS=500 make test-soak`, commit 84fe54f) passed. Averages of the first and last quarter: goroutines 14 → 15 (each API replica), 70 → 75 and 75 → 70 (Control Managers); memory 18.7 → 27.9 MiB and 18.7 → 27.7 MiB (API), 31.7 → 49.4 MiB (each Control Manager). Both are inside the soak's margins, which are loose: 2 h does not show whether memory has stopped growing. Every host in the soak and the drift timing is the same machine behind a stand-in executor.

### SSH and agent baseline on local containers

`make bench-real-hosts` starts the SSH fixtures and a throwaway monolith, registers the three SSH fixtures (`deployments/testing/`) and one agent container, and runs `BenchmarkRealHosts` (`test/bench`) through the public API, so SSH, agent delivery and the command are included. The benchmark alone works against any control plane; its variables are listed in `test/bench/real_test.go`.

Measured 2026-12-03 on an Intel i7-9750H laptop (12 threads, 16 GiB), macOS 26.7.3, Go 1.27.4, monolith with the memory broker and a plaintext agent gateway (development settings), Docker 29.9.3 (3 CPU VM), OpenSSH 10.3p1 with default `MaxStartups 10:30:100`, `ssh.maxConcurrent` 32, 4 workers, run concurrency 10, 20 iterations, one run each. **These are containers on one machine, not real hosts**: no network distance, shared CPU, and each "30 host" fleet is 3 servers registered 10 times. Latencies are milliseconds, p50 / p95.

| Scenario | SQLite, 30 SSH records | PostgreSQL 16, 30 SSH records | SQLite, 3 SSH records |
|---|---|---|---|
| Host check, 10 at a time (per check) | 126 / 1106 | 130 / 1127 | 45 / 1044 |
| `uptime` on all SSH hosts, end to end | 900 / 1081 | 1013 / 1141 | 519 / 1534 |
| 8 such Operations at once, per Operation | 3436 / 5304 | 5462 / 7567 | 1114 / 2165 |
| Failed targets in those | 879 of 4800 | 684 of 4800 | 0 of 480 |
| `system.facts` on 1 agent, end to end | 518 / 1468 | 497 / 550 | 518 / 1471 |

With 3 records, 16 Operations at once also failed 0 of 960 targets (p50 / p95 2072 / 3120). Operation times include the 500 ms worker tick. The p95 values near 1 s and 1.5 s were not investigated.

The failed targets (`remote_execution_failed`) go with `sshd` refusing connections: its log shows `drop connection ... Maxstartups`. With 10 records per server, one Control Manager opens up to 32 sessions across 3 servers, above the 10 unauthenticated connections each accepts before it starts dropping.

**Fleet-wide SSH admission: not added.** `ssh.maxConcurrent` already bounds one process, and nothing here showed the control plane or a distinct server running out. The limit that was hit belongs to a single server. There is no per-host limit across Operations: if several records or many replicas reach one server, expect drops unless its `MaxStartups` is raised or `ssh.maxConcurrent` lowered. Runs are not retried unless submitted with `--retry`.

Not measured: real hosts or networks, more than 3 servers or 1 agent, several replicas, an external broker, TLS on the agent connection.
