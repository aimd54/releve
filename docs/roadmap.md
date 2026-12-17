# Roadmap

## First version

Released as v0.1.0 on 2026-12-16.

| Part | State |
| --- | --- |
| Push gate | built and tested |
| Session image and `session-init` | built and tested, with gellee v0.4.0: the memory store and opencode's status at session start |
| Chart and egress proxy | rendered and checked, with the proxy's image; sessions run on kind in the end to end test |
| Command-line tool | built and tested against a fake kubectl, and against kind in the end to end test |
| End to end on kind | built and tested in CI: the lifecycle, and the security checks of the gate, the network, the credentials and the Role |
| Signed releases | v0.1.0 published: images, chart and binaries; also checked on a local registry in CI |

## After the first version

- Builder profiles, each session with a BuildKit of its own in a
  builder namespace, created with the claim and deleted at `stop`:
  denied by default with the session's egress, no network for `RUN`
  steps unless the profile allows it, no cache shared between
  sessions, a client certificate per session. A shared builder runs
  build steps outside the session's network policy and lets sessions
  reach each other through its cache.
- Profiles: running containers (sysbox or Kata), virtual machines and
  KVM (a VM provider, or Kata with nested virtualization), cluster work
  (credentials and network access to the cluster).
- Providers: Docker and virtual machines.
- Dispatch: an A2A endpoint, and a status field naming the next profile.
- Orchestration by Opus over several sessions.
- An authenticated route to `opencode serve` for a mobile client; an
  interface of releve's own if dispatch or other agents need one.
- The session image pre-installs the toolchain versions the profiles
  expect, so a warm pod has them before `mise install`.
- An opencode profile reached through `attach` alone (interface
  `terminal`).
- A login for Claude sessions started without a person that keeps
  Remote Control.
- gellee: opencode usage in the collector, sessions on the Workers page.
- Pause and resume, expiry of idle sessions (Agent Sandbox's
  `shutdownTime`), pushing built images.
- One forge account per profile, once sessions run unattended or
  third-party models join; with dispatch's service, per-session tokens
  minted outside the pod, so the push gate holds no long-lived key.
- Push gate hardening: one environment for the hook and the server;
  a mirror that fails to update after the forge accepted a push; fsck
  settings applied to mirrors created before they existed; refusing
  `.git` spellings that only some platforms fold (`git~1`, `.git.`) in
  the gate's own path rule as well as through fsck; reaping the
  processes git leaves to the gate, which runs as PID 1 of its
  container. Not measured yet:
  a mirror's first fetch and disk use on a large repository, and two
  concurrent pushes to one mirror.
- Upstream: an opencode harness for kagent once opencode on Qwen is
  known to work; contributions to Agent Sandbox as needs appear.
