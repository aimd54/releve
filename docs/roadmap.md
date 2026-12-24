# Roadmap

## First version

Released as v0.1.0 on 2026-12-16. v0.2.0, on 2026-12-21, holds the fixes
and documentation from the first real task, and was checked with real
agents on an installation upgraded from v0.1.0. v0.2.1, on the same day,
makes `releve open` wait for a session that is still starting. v0.2.2,
on 2026-12-23, limits the node disk space a session can use, lets pushes
over 1 MiB through the gate, and runs opencode in the terminal. v0.3.0,
on 2026-12-24, pauses and resumes sessions, and ends pushes that are cut
short.

| Part | State |
| --- | --- |
| Push gate | built and tested |
| Session image and `session-init` | built and tested, with gellee v0.5.0: the memory store and opencode's status at session start |
| Chart and egress proxy | rendered and checked, with the proxy's image; sessions run on kind in the end to end test |
| Command-line tool | built and tested against a fake kubectl, and against kind in the end to end test |
| End to end on kind | built and tested in CI: the lifecycle, and the security checks of the gate, the network, the credentials and the Role |
| Signed releases | v0.3.0 published: images, chart and binaries; also checked on a local registry in CI |

## What comes next

The work is tracked in
[GitHub issues](https://github.com/aimd54/releve/issues), grouped by
milestone:

| Milestone | What it holds |
| --- | --- |
| [Push gate hardening](https://github.com/aimd54/releve/milestone/2) | The gate under load, on large repositories, and with the processes git leaves behind |
| [Profiles](https://github.com/aimd54/releve/milestone/3) | What a session can run: image builds, containers, virtual machines, cluster work, other providers |
| [Dispatch](https://github.com/aimd54/releve/milestone/4) | Sessions started by a service or another agent |
| [Session lifecycle](https://github.com/aimd54/releve/milestone/5) | Logins, pause, resume, expiry, and the tools a session starts with |

Two pieces of work belong to gellee: opencode usage in the collector
([gellee#50](https://github.com/aimd54/gellee/issues/50)), and sessions
on the Workers page
([gellee#53](https://github.com/aimd54/gellee/issues/53)).

## Decisions

The decisions behind the first version are in the
[decision records](adr/README.md). These bind later work and have no
record yet:

- Each session that builds images gets a BuildKit of its own. A shared
  builder runs build steps outside the session's network policy and lets
  sessions reach each other through its cache.
- Profiles share one forge account until sessions run unattended or
  third-party models join; each profile then gets its own.
- With dispatch, tokens are minted per session outside the pod, so the
  push gate holds no long-lived key.
