# ADR-121: Machinarchy is change control for Linux servers, and configuration management is one kind of change

**Status:** Accepted 2026-12-24 (owner). Proposed 2026-12-24.
**Date:** 2026-12-24
**Decides:** the product identity in `docs/product/product-vision.md` §1, and stage M in §5
**Amends:** ADR-067 (Decision 1: configuration management is no longer the product goal by itself)
**Builds on:** ADR-066 (approval), ADR-076 to ADR-078 (configurations, plans, modes), ADR-081 (Operations carry tasks), ADR-085 to ADR-088 (rollouts and workflows)

## Context

- The repository described the product in different ways: the README as a tool that runs commands, the product vision as a configuration and operations platform. A visitor could not tell what to compare it with, and nothing told us which feature to refuse.
- One engine already carries both. A command (`exec.run`) and a configuration apply (`config.apply`) are tasks of an Operation (`internal/domain/resource/task.go`), with the same targets, audit and at-most-once dispatch.
- The gate in front of that engine is weaker than the engine:
  - approval is off until it is set, and it knows only the number of hosts and the program's name (`internal/domain/run_approval.go`), not the environment or the arguments;
  - four places decide an approval: `decideApproval`, `decideRollout`, `decideWorkflowRun` and `ApproveConfigEnforcement` in `internal/service/`;
  - they refuse the person who asked, but not an account that this person just added and made an owner. Tried on v0.52.0: such an account approved the run.
- Configuration management is built and hard to switch on:
  - the host's allow list needs lines such as `config.apply file /etc/myapp/`, and nothing in the product writes them: `hosts prepare` takes bare task names only (`internal/domain/resource/prepare.go`), and a bare `config.apply` allows nothing on the host;
  - a changed file does not restart its service;
  - an assignment in `enforce` mode cannot be rolled out in batches (ADR-085 §6).

## Decision

### 1. One product

Machinarchy is change control for Linux servers. A person or a program asks for a change, the exact change is shown, the right person says yes where a rule asks for it, it is sent once, and what happened is written down.

### 2. Two kinds of change, one gate

Running a command and changing a configuration are both changes. They keep their own forms and pages. They share the rules, the approval and the record. A schedule, an API token and a drift check ask for changes like a person does and pass the same gate. `enforce` means that this kind of change was approved beforehand (ADR-078 §3).

Configuration management stays a full part of the product. It is not a second product with its own roadmap.

### 3. One story decides what is built

Stage M in `docs/product/product-vision.md` is done when this works from start to finish:

> Change the nginx configuration on ten servers, see the difference on each host, have a second person approve it, try one server, do the rest, restart nginx where its file changed, and read afterwards who asked, who agreed and what happened.

A feature that this story does not need waits.

### 4. Approval before configuration

Where both need work, approval comes first. `enforce` changes hosts with nobody watching, so it can be no safer than the approval behind it. Two small configuration fixes that change no trust boundary may go earlier: printing the allow-list lines a configuration needs, and refusing a name in `hosts prepare` that would allow nothing.

### 5. What waits while stage M is open

New item types beyond the six, templating or a playbook language, new workflow features, compliance packs, and anything that creates machines or cloud resources.

### 6. What this does not decide

How approval rules look, who may approve, how `enforce` is batched and whether the brokers stay are questions D29 to D32 in the product vision. D30 was answered with this ADR; the others are open. Each gets its own ADR before it is built.

## Consequences

- The README, the product vision and `docs/product/status.md` say the same thing. New pages follow them.
- ADR-067 stays in force for how configuration management is built: no second engine, the same behaviour over SSH and the agent, no shell providers, plan before apply.
- Ansible, Salt and Puppet are no longer the measure for features. People who want a full replacement for them will not find it here.
- "Change control" promises more than the approval of today does. Until stage M is done, the README says what approval does not see yet.
- Commands stay SSH-only (ADR-057, ADR-075), so an agent host takes one of the two kinds of change. The README says so. Changing it needs its own decision.

## Alternatives considered

- **Configuration management as the product (ADR-067 as written):** users would compare it with Ansible by its number of modules. Six item types and one maintainer cannot win that comparison.
- **Commands and approval only, without configuration management:** a smaller product, but it gives up the part that shows a real difference before a change, and work that is done.
- **A unified control plane for everything:** the hardest to explain and the most expensive to build, and it gives no reason to refuse a feature.
- **Two products side by side:** two roadmaps for one maintainer.
