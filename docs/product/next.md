# What comes next

What is planned, in this order. It is a plan and not a promise: there are no
dates, and what people report from real servers moves to the front. What is
already there is in the [changelog](../../CHANGELOG.md).

## Built lately

- **A code at sign-in for owners**, released in 0.62.0
  ([decision](../adr/ADR-123-second-factor-and-fresh-codes-for-owners.md)).
- **Hosts prepared from Machinarchy**: the list of what a host allows is filled
  in without editing a file on it
  ([decision](../adr/ADR-133-hosts-are-prepared-from-machinarchy.md)). Released
  in 0.62.0 for a workspace with two owners, and in 0.63.0 for one owner, with
  the finished command after an import.
- **A copied server is noticed**, released in 0.63.0
  ([decision](../adr/ADR-134-one-agent-identity-one-machine.md)).
- **A role in one environment is enough for the work there**, released in 0.63.0
  ([decision](../adr/ADR-131-who-may-do-what.md)). The CLI also says who may do
  what, and where a file on a server comes from
  ([files](../adr/ADR-132-configuration-files.md)).
- **New servers join by themselves over SSH**, released in 0.63.0
  ([how](../user/join.md)).
- **The CLI trusts a server in your own network without a file**, released in
  0.64.0: it shows a fingerprint, as SSH does
  ([decision](../adr/ADR-136-cli-trusts-a-servers-own-authority-by-fingerprint.md)).
  Since 0.65.0 `machinarchy server init` prints the command with the
  fingerprint in it, and turns agents on for a new server.
- **Pages for who may do what, and for files**, released in 0.66.0
  ([decision](../adr/ADR-131-who-may-do-what.md),
  [files](../adr/ADR-132-configuration-files.md)): see in the browser what
  `machinarchy rights` and `machinarchy files` say.
- **The agent comes with one paste**, released in 0.67.0
  ([how](../operator/agents.md#enrolling-a-host)): the server hands out the
  installer and the agent, so a host needs no internet for it. With an assignment
  named, what it may change as root stands in the same line.

## Now

| What | Why |
|---|---|
| **New servers join by themselves through their agent** ([decision](../adr/ADR-129-new-servers-join-by-themselves.md)) | A server that Machinarchy cannot reach over SSH is in the list too, with its environment and tags |

## Then

| What | Why |
|---|---|
| **Approval rules that know the environment and the command** ([picture](../design/screens/Rules.png)) | In production, `systemctl status` starts at once and `systemctl restart` waits for a second person |
| **People who may approve but not run,** and a message when a change waits | The right person decides in time |
| **A changed file restarts its service** | A new nginx configuration is used at once, not at the next restart |
| **One switch that stops new runs** ([proposal](../adr/ADR-127-one-switch-stops-new-runs.md), [picture](../design/screens/StopRuns.png)) | When something goes wrong, nothing new starts until an owner says so. Not decided yet |
| **Schedules and the audit trail in the browser** | Switch a schedule on or off, and read who did what, without the CLI |
| **One host first, then the rest** | A command that fails on many hosts stops early |
| **`machinarchy demo`** | Try asking, approving and running on your own computer, with practice hosts |
| **Sign in with your company account** ([decision](../adr/ADR-115-sign-in-through-one-identity-provider.md)) | One account for everything. A local sign-in stays possible |

## Not planned

- **Graphs of CPU and memory.** Monitoring tools do that better.
- **A terminal in the browser.** It would go around the list of allowed commands
  and the approvals.
- **Looking for hosts in your network by itself,** or running anything on a host
  because it was added.
- **Creating servers or cloud resources.** Machinarchy starts where a server
  exists.

## Something is missing

[Suggest it on GitHub](https://github.com/machinarchy/machinarchy/issues/new?template=feature_request.yml),
and say what you want to do and on how many servers. Why the product goes this
way is in the [product vision](product-vision.md).
