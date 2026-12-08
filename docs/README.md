# Documentation

Pick the entry point that matches what you are doing. The project itself is introduced in the [README](../README.md).

- [I use Machinarchy](#user): I run the CLI or call the API.
- [I operate Machinarchy](#operator): I deploy and look after a server.
- [I work on the code](#developer): I change Machinarchy.

## User

Start with the [CLI guide](cli/README.md), or the [full user guide](cli/user-full-guide.md) for a hands-on lab with three SSH servers.

| Page | For |
|---|---|
| [Commands and output](cli/commands.md) | what each command does and prints |
| [Servers and credentials](cli/configuration.md) | files, environment variables and precedence |
| [Scripts and CI](cli/ci.md) | using the CLI without a person |
| [CLI examples](cli/example-cli.md) | commands to copy |
| [Use cases](examples/example-usecases.md) | workflows through the API and CLI |
| [API reference](api/README.md) | the OpenAPI document |
| [Troubleshooting](cli/troubleshooting.md) and [messages](cli/messages.md) | an error or warning from the CLI |
| [Migrating from the earlier CLI](cli/migration.md) | old commands and their replacements |

## Operator

Start with the [operations guide](operations.md): configure, deploy, observe and stop the server.

| Page | For |
|---|---|
| [Runbook](runbook.md) | a symptom, how to confirm it and what to do |
| [Security assessment](SECURITY.md) | assets, trust boundaries and known risks |

## Developer

Set up with [prerequisites](development/prerequisites.md), [getting started](development/getting-started.md) and the [local environment](development/local-environment.md); [contributing](../CONTRIBUTING.md) has the change rules.

To learn the system, read in this order:

1. [README](../README.md): what it is and its processes.
2. [Code map](../internal/README.md): what each `internal/` folder is for.
3. [Glossary](glossary.md): what the words mean here.
4. [Walkthroughs](flows/README.md): one request followed through the code.
5. [Architecture](architecture.md): the system as it is.
6. [Decision records](adr/README.md): why it is that way.

| Page | For |
|---|---|
| [Run and development examples](examples/example.md) | running the processes and the build commands |
| [Development troubleshooting](development/troubleshooting.md) | common local failures |
| [Item provider contract](architecture-provider-contract.md) | the accepted design of configuration item providers |
| [Managing one file](examples/config-file-item.md) | a worked example of that design |
| [CLI specification](cli/spec/01-summary.md) | the design the CLI was rebuilt from; not a user guide |

## Product

- [Roadmap](ROADMAP.md): the record of what has shipped.
- [Product vision](product-vision.md): direction and the order of future work.
- [History](history/README.md): frozen records, not kept up to date.
