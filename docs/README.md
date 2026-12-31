# Documentation

Pick the entry point that matches what you are doing. The project itself is introduced in the [README](../README.md).

- [I use Machinarchy](#user): I run the CLI or call the API.
- [I operate Machinarchy](#operator): I deploy and look after a server.
- [I work on the code](#developer): I change Machinarchy.

## User

New here? [Install and start](user/install-and-start.md) takes you to a first command on a host. Then read the [CLI guide](user/README.md), or the [full user guide](user/user-full-guide.md) for a hands-on lab with three SSH servers.

| Page | For |
|---|---|
| [Install and start](user/install-and-start.md) | installing the CLI, tab completion, signing in, a first host and a first command |
| [Commands and output](user/commands.md) | what each command does and prints |
| [Import a file](user/import.md) | hosts, templates and configurations from one file, the first time and every time |
| [Remove Machinarchy from a host](user/remove-from-host.md) | what is on a host, how to take it away, and what stays |
| [Servers and credentials](user/configuration.md) | files, environment variables and precedence |
| [Scripts and CI](user/ci.md) | using the CLI without a person |
| [CLI examples](user/README.md#examples) | commands to copy |
| [Web UI](user/web-ui.md) | signing in and running a program in the browser |
| [API walkthrough](user/api-walkthrough.md) | workflows through the API and CLI |
| [API reference](api/README.md) | the OpenAPI document |
| [Troubleshooting](user/troubleshooting.md) and [messages](user/messages.md) | an error or warning from the CLI |
| [Which tool when](user/which-tool.md) | Machinarchy beside Ansible, Rundeck and plain SSH, and what they do better |
| [Migrating from the earlier CLI](user/migration.md) | old commands and their replacements |

## Operator

Start with the [operator guide](operator/README.md): configure, deploy, observe and stop the server.

| Page | For |
|---|---|
| [Install the server](operator/install.md) | one server with Docker: HTTPS, first owner, backup, restore, update |
| [Deploy and high availability](operator/deploy.md) | processes, high availability, containers, Kubernetes, deployment profiles |
| [Settings](operator/settings.md) | configuration, execution policy, proxy, rate limits, sessions, timeouts |
| [Agents and enrolment](operator/agents.md) | agent gateway, certificates, signing key, delivery, enrolment, capability Operations |
| [Execution and host keys](operator/execution.md) | run approval, SSH host keys, detached and privileged tasks, schedules, output retention |
| [Observability](operator/observability.md) | metrics, queues, audit anchors, host facts and packages |
| [Backup, upgrades and objectives](operator/maintenance.md) | keys, backup and restore, upgrades, recovery and service objectives |
| [Upgrade notes](operator/upgrade-notes.md) | breaking changes and behaviour changes by release |
| [Runbook](operator/runbook.md) | a symptom, how to confirm it and what to do |
| [Security assessment](operator/threat-model.md) | assets, trust boundaries and known risks |

## Developer

Set up with [prerequisites](developer/prerequisites.md), [getting started](developer/getting-started.md) and the [local environment](developer/local-environment.md); [contributing](../CONTRIBUTING.md) has the change rules.

To learn the system, read in this order:

1. [README](../README.md): what it is and its processes.
2. [Code map](../internal/README.md): what each `internal/` folder is for.
3. [Glossary](developer/glossary.md): what the words mean here.
4. [Walkthroughs](developer/flows/README.md): one request followed through the code.
5. [Architecture](developer/architecture.md): the system as it is.
6. [Decision records](adr/README.md): why it is that way.

| Page | For |
|---|---|
| [Development troubleshooting](developer/troubleshooting.md) | common local failures |
| [Item provider contract](developer/architecture-provider-contract.md) | the accepted design of configuration item providers |
| [Managing one file](developer/config-file-item.md) | a worked example of that design |
| [CLI specification](reference/cli-spec/01-summary.md) | the design the CLI was rebuilt from; not a user guide |

## Product

- [Status](product/status.md): the record of what has shipped.
- [What comes next](product/next.md): the short list of what is planned, and what is not.
- [The website and the demo](../site/README.md): the page at <https://machinarchy.github.io/machinarchy/> and the web UI to click through there.
- [Product vision](product/product-vision.md): direction and the order of future work.
- [History](history/README.md): frozen records, not kept up to date.

## Brand

- [Brand](brand/README.md): voice, colours, type, the logo, the mascot and the banner, for the README, docs and the coming web UI.
- [Web UI design](design/README.md): an exported copy of the web UI design file (a picture and the source of each screen) to build and check the UI against. Never edited by hand: export it again.
- [Design parity](developer/design-parity.md): how far the web UI matches each design screen, and what differs.
