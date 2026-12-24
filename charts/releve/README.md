# releve chart

Renders each profile into an Agent Sandbox `SandboxTemplate` and a
`SandboxWarmPool`, both named after the profile, and deploys one egress
proxy (Smokescreen) per profile. Install it into the sessions'
namespace, after Agent Sandbox with its extensions.

## Installing from the registry

Each release pushes the chart to `ghcr.io/aimd54/charts`, signed, with
the push gate, the proxy and the opencode session image already set to
the digests released with it:

```sh
helm install releve oci://ghcr.io/aimd54/charts/releve --version <v> \
  -n <namespace> -f values.yaml
```

The images are linux/amd64 only. A `claude-code` profile needs
`images.session.claudeCode`, an image each installation builds. The
[installation guide](https://github.com/aimd54/releve/blob/main/docs/install.md)
covers that build and the cosign commands that verify the chart and each
image by digest.

## What it renders

Per profile:

- `SandboxTemplate`: the session container (the agent's image, HOME on
  a volume of its own), the push gate as a native sidecar holding the
  forge credential, the claim's annotations as a file in both, and a
  network policy that reaches cluster DNS, the forge, agentgateway for
  gateway profiles, and the profile's proxy. Ingress is closed. A failed
  pod is recreated; a claim cannot inject variables or volumes.
- `SandboxWarmPool`: `warm` pods ready (one by default), replaced when
  the template changes.
- `releve-proxy-<profile>`: Smokescreen with the profile's allowlist,
  its Service on port 3128, and a policy that admits the profile's
  sessions only and lets the proxy reach TCP 443 outside private
  ranges.

Once:

- Role `releve-session-user`: claims (create, get, list, delete), pods
  (get, list), exec and port-forward; bound to `rbac.subjects`.
- With `pause.policy`, a ValidatingAdmissionPolicy and its binding, both
  `releve-pause-<namespace>`; with `pause.enabled`, `get` and `patch` on
  Sandboxes in that Role.
- NetworkPolicy `releve-default-deny` for the whole namespace, unless
  `defaultDenyPolicy` is false.

## Values

| Value | Meaning |
| --- | --- |
| `images.session.claudeCode`, `images.session.opencode` | Session image per agent, by digest; a released chart leaves Claude Code's empty |
| `images.gate`, `images.proxy` | Push gate and proxy images, by digest |
| `imagePullSecrets` | Names of the registry Secrets the session and proxy pods pull their images with, created by hand |
| `forge.url`, `forge.user` | The forge (https) and the sessions' account |
| `forge.credentialSecret` | Secret and key holding the account's token, or the GitHub App's private key, created by hand |
| `forge.githubApp` | `appId`, `installationId` and optionally `apiUrl` of a GitHub App, in place of the account's token |
| `forge.caConfigMap` | ConfigMap name and key of the CA that signed the forge's certificate, for a forge behind a private CA; mounted into the push gate only |
| `forge.stallTimeout` | How long the forge may stay silent before the gate ends a fetch or a push, in hours, minutes and seconds (`90s`, `2m30s`); empty uses the gate's default, one minute. [Slow hooks on the forge](../../docs/architecture.md#push-gate) need more |
| `forge.egress` | NetworkPolicy egress rules that reach the forge |
| `author`, `committer` | Name and email of the user and of the account |
| `state.repository`, `state.branch` | gellee's state repository |
| `memory.repository` | The memory store |
| `dns.namespace`, `dns.podLabels` | Where cluster DNS runs |
| `gatewayEgress` | NetworkPolicy egress rules that reach agentgateway |
| `storage.className`, `storage.size` | The session volume; the push gate's mirrors are on the node's ephemeral storage instead |
| `storage.mirrorSize` | The most a session's push gate may keep on the node's ephemeral storage, 10Gi by default; the kubelet evicts a pod that goes over |
| `storage.scratchSize` | The session container's ephemeral-storage limit, 10Gi by default, for what a session keeps outside its home directory, `/tmp` and its log included; the kubelet evicts a pod it measures over the limit, which is [not a quota](../../docs/architecture.md#push-gate). A profile's `resources.limits.ephemeral-storage` overrides it |
| `proxy.idleTimeout`, `proxy.resources` | The proxies |
| `rbac.subjects` | Who may run sessions |
| `pause.policy`, `pause.enabled` | Whether session users may pause and resume sessions, and the admission policy that limits them to it; both false by default, [turned on in that order](../../docs/install.md#letting-session-users-pause) |
| `profiles.<name>` | See `values.yaml` for each field |

A profile's `interface` depends on its agent; the schema refuses any
other pair:

| `agent` | `interface` | Reached with |
| --- | --- | --- |
| `claude-code` | `remote-control` | the claude.ai app, `releve open` for its link |
| `claude-code` | `terminal` | `releve attach` |
| `opencode` | `opencode-web` | `releve open`, a browser signed in to `opencode serve` |
| `opencode` | `terminal` | `releve attach`; no web interface, port or password to reach |

The kubelet evicts a session pod that it measures using more than
`storage.mirrorSize` plus `storage.scratchSize` of its node's ephemeral
storage. The pod requests none of it, so the scheduler places pods
without counting their disk: size both values for the nodes and the
number of sessions, or set `resources.requests.ephemeral-storage` on a
profile, with its limit beside it, to reserve some.

Allowlists hold host names only: an IP literal, a port or a glob other
than a leading `*.` fails the render. Claude Code profiles get
Anthropic's API and login hosts added. Values belonging to an
installation stay in that installation's own repository.

## GitHub App

With `forge.githubApp` set, the push gate mints an installation token
per session, limited to the session's repositories, in place of the
account's token; `forge.user` is then unused, but the schema still
requires a placeholder value. Create the Secret from the
app's private key; the key name is the value of
`forge.credentialSecret.key`:

```sh
kubectl create secret generic releve-forge \
  --from-file=token=app.pem
```

Give the app the permissions Contents (read and write) and Metadata
(read), and install it on the account that owns the configured state
and memory repositories. The gate refuses a session repository whose
owner differs from that owner; it does not check that the
installation's account matches it. `appId` and `installationId` are
decimal numbers. The gate reaches `apiUrl` (default
`https://api.github.com`) as well as `forge.url`, so `forge.egress` must
allow both.

## Checks

`make test-chart` renders the chart with `ci/test-values.yaml` and
checks it; `make test-chart-cluster` runs it against a kind cluster;
`make test-image-proxy` builds the proxy and checks its decisions.
