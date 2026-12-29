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
  in 0.62.0 for a workspace with two owners. For one owner, and the finished
  command after an import, it is built and not released yet.

## Now

| What | Why |
|---|---|
| **A copied server is noticed** ([decision](../adr/ADR-134-one-agent-identity-one-machine.md)) | A clone with the same agent gets no work in the name of the real server, so the record stays true |
| **A role in one environment is enough for the work there** ([decision](../adr/ADR-131-who-may-do-what.md)), and you can ask who may do what and where a file on a server comes from ([files](../adr/ADR-132-configuration-files.md)) | Nobody needs a role in the whole workspace to look after staging |

## Then

| What | Why |
|---|---|
| **The agent comes with one paste** ([decision](../adr/ADR-135-agents-join-with-one-paste.md)) | No certificate to make, and a host does not need the internet for it |
| **New servers join by themselves** ([decision](../adr/ADR-129-new-servers-join-by-themselves.md)) | A server made by a script or a cloud is in the list, with its environment and tags, without anybody adding it |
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
