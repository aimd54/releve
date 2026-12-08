# Architecture

| Piece | What it is | What it does |
| --- | --- | --- |
| Profile | Helm values | Names the agent, the model endpoint, the image, resources, secrets, the interface and the egress allowlist |
| Session image | Signed OCI image | A base (git, tmux, mise, gellee) and one layer per agent |
| Push gate | Container in the session pod, its own image | Holds the forge credential and serves git on localhost, forwarding only the fetches and pushes the session may make |
| Egress proxy | Smokescreen, one Deployment per profile in the session namespace | HTTP CONNECT with the profile's host allowlist, the sessions' only way to the internet |
| `session-init` | Program in the image, the container's entrypoint | Waits for the claim's annotations, prepares the workspace, runs gellee's session start, starts the agent and its interface in tmux |
| Chart | Helm chart | Renders each profile into an Agent Sandbox `SandboxTemplate` with its network policy, and a `SandboxWarmPool` |
| CLI | Go binary | `start`, `list`, `attach`, `open`, `stop`, through the user's cluster credentials |

```text
 your machine                Kubernetes cluster
+------------+  claim   +---------------------------------+
| CLI        |--------->| Agent Sandbox controller        |
| start      |          |  SandboxTemplate per profile    |
| attach  ---+--exec--->|  session pod                    |
| open    ---+--port--->|   workspace volume: the branch  |
+------------+  forward |   agent in tmux + gellee hooks  |
                        |   push gate (forge credential)  |
                        +----+-----------+-----------+----+
                   HTTPS_PROXY |  model calls |       | git
                        v                     v       v
                  egress proxy         agentgateway   forge: project,
                  (allowlist)          -> local or    state, memories
                        |              paid models
                        v
                  Anthropic, package registries
```

Interfaces in the first version:

- Claude sessions are steered from the claude.ai app through Remote
  Control.
- opencode sessions are reached with `open`, which port-forwards to
  `opencode serve` (its API and web interface, behind a password) and
  opens a browser. No ingress until an authenticated route for a
  mobile client is added.
- Any session can be reached with `attach`, the tmux terminal.

## Push gate

`releve-gate` runs in the session pod beside the agent, as another
user, with the forge credential mounted only into its container. It
listens on a loopback address and serves three repositories: the
session's, the state repository and the memory store. It serves
nothing until the pod's annotations name the session.

On every ref advertisement it fetches the repository's branches and
tags from the forge into a bare mirror. A push lands in the mirror's
quarantine; the `pre-receive` hook checks each command and its commits,
then forwards the push to the forge with `git push --atomic`. The
mirror's refs move only when the forge accepted.

| Repository | Ref accepted | Commits |
| --- | --- | --- |
| the session's | `refs/heads/<session branch>`, under `agent/` | fast-forward |
| state | `refs/heads/main` | fast-forward, no merge commit, paths only `<project>.md` and `private/<project>/` |
| memories | `refs/heads/releve/<session>` | fast-forward |

Deletions are refused everywhere, and any other repository gets HTTP
403.
