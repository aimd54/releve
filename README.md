<!-- markdownlint-disable MD033 MD041 -->
<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/mark-dark.svg">
  <img src="docs/assets/mark-light.svg" alt="" width="64" height="64">
</picture>

# releve

**Run Claude Code and opencode sessions in Kubernetes, each on one
branch, with the forge credential out of the agent's hands.**

[Use](#use) | [Install](docs/install.md) |
[Documentation](#documentation) | [Contributing](CONTRIBUTING.md)

</div>
<!-- markdownlint-enable MD033 MD041 -->

![On a laptop, releve start claims a session for the branch agent/heddle.
In the session's pod, the agent pushes through the push gate, which holds
the forge credential. The push to agent/heddle reaches the forge; the
push to main is refused.](docs/assets/readme-hero.svg)

## What you get

- A profile per way of working: the agent, the model, the image, the
  tools installed in advance and the hosts a session may reach, as Helm
  values.
- A fresh pod per session, claimed from a warm pool, on one `agent/`
  branch, and deleted once its work is pushed. Where the chart allows it,
  a session can be paused and resumed with its workspace.
- A push gate beside the agent that holds the forge credential and
  forwards only the pushes the session may make.
- A network policy that lets a session reach cluster DNS, the forge, the
  model gateway if its profile uses one, and an egress proxy. The proxy,
  one per profile, opens the rest of the network by an allowlist of hosts.
- Work that passes from one session, or one model, to the next through
  the branch and the project's status file, kept by
  [gellee](https://github.com/aimd54/gellee).

## Use

From a checkout on an `agent/<topic>` branch, with kubectl and a context
for the cluster where the chart is installed:

```bash
releve -n <namespace> start --profile <profile>
releve -n <namespace> list
releve -n <namespace> attach     # the session's terminal
releve -n <namespace> open       # its web interface, if its profile has one
releve -n <namespace> pause      # free its compute, keep its workspace
releve -n <namespace> resume
releve -n <namespace> stop
```

A command without a session name acts on the session of the current
repository and branch. `pause` and `resume` need the chart's
[`pause` values](docs/install.md#letting-session-users-pause).

## Install

releve is a chart for the cluster and a command-line tool for your
machine. See [docs/install.md](docs/install.md), which also covers
building the Claude Code image and verifying a release.

Read [its limits outside the chart](docs/install.md#limits-outside-the-chart)
before the first session: they are settings of your forge and cluster.

## Status

Tests on kind cover a session's lifecycle and its security checks, with a
stub in place of the agent. The workflow releve is designed for, planning
a change with one model and implementing it with another on the same
branch, has been run on one real task: Claude Opus wrote the plan, and
Qwen implemented it from the status file.

## Documentation

[Architecture](docs/architecture.md) |
[Decision records](docs/adr/) |
[Chart](charts/releve/README.md) |
[Releasing](docs/releasing.md) |
[Roadmap](docs/roadmap.md)

Contributing: [CONTRIBUTING.md](CONTRIBUTING.md) | Security reports:
[SECURITY.md](SECURITY.md) | Licence: [Apache-2.0](LICENSE)

releve is an independent personal project, unaffiliated with any company
or organization. The name comes from the French *prendre la relève*, to
take over the next shift. Claude and Claude Code are trademarks of
Anthropic, PBC. Kubernetes is a registered trademark of The Linux
Foundation.
