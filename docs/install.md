# Installation

The chart goes into the cluster once per namespace of sessions. The
command-line tool goes on every machine you start sessions from.

Below, `X.Y.Z` is a version from the
[releases page](https://github.com/aimd54/releve/releases). Image and git
tags carry a leading `v`; the chart's version and the archives' names do
not.

## What it needs

- A Kubernetes cluster with linux/amd64 nodes, a network plugin that
  enforces NetworkPolicy, and
  [Agent Sandbox](https://github.com/kubernetes-sigs/agent-sandbox) with
  its extensions. The tests run on Kubernetes 1.37 with Agent Sandbox
  v1.0.13.
- An https forge, with an account for the sessions or a GitHub App.
- The private state repository and memory store of
  [gellee](https://github.com/aimd54/gellee/blob/main/docs/install.md),
  on that forge.
- Helm, and `kubectl` on every machine that runs the tool.
- [cosign](https://github.com/sigstore/cosign), to verify a release.

## Agent Sandbox

Install the `sandbox-with-extensions.yaml` asset of an Agent Sandbox
release:

```bash
kubectl apply --server-side -f \
  https://github.com/kubernetes-sigs/agent-sandbox/releases/download/v1.0.13/sandbox-with-extensions.yaml
```

The manifests in that repository's `k8s/` directory name their image with
a `ko://` placeholder, which a cluster cannot pull. Its Helm chart copies
`image.tag` into a label, so a tag that carries a digest is refused; to
pin the controller by digest, edit the image in the release asset.

Check that the extensions are there:

```bash
kubectl get crd \
  sandboxclaims.extensions.agents.x-k8s.io \
  sandboxtemplates.extensions.agents.x-k8s.io \
  sandboxwarmpools.extensions.agents.x-k8s.io
kubectl -n agent-sandbox-system rollout status \
  deployment/agent-sandbox-controller
```

The first command lists three definitions, and fails if one is missing.

## The command-line tool

Archives are published for Linux (amd64, arm64) and macOS (arm64):

```bash
version=X.Y.Z
base=https://github.com/aimd54/releve/releases/download/v$version
curl -fLO "$base/releve_${version}_linux_amd64.tar.gz"
curl -fLO "$base/checksums.txt"
curl -fLO "$base/checksums.txt.sigstore.json"
```

Check the signature of the checksums, then the archive against them:

```bash
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

On macOS, the last command is `shasum -a 256 --check --ignore-missing
checksums.txt`. Then put the binary on your `PATH`:

```bash
mkdir -p ~/.local/bin
tar -xzf "releve_${version}_linux_amd64.tar.gz" -C ~/.local/bin releve
releve version
```

From a checkout, `make build` writes `bin/releve`.

## The Claude Code image

The release publishes the images of the push gate, the egress proxy and
opencode sessions. The Claude Code image is not published, because Claude
Code's licence grants no right to redistribute it
([ADR 0008](adr/0008-claude-code-image-not-published.md)). For profiles
whose agent is `claude-code`, build it from the release's tag and push it
to a registry the cluster can pull from, and keep that registry private:

```bash
git clone --branch vX.Y.Z https://github.com/aimd54/releve.git
cd releve
docker buildx build --platform linux/amd64 \
  -f images/session/Dockerfile --target claude-code \
  -t registry.internal/releve-session-claude-code:vX.Y.Z --push .
docker buildx imagetools inspect \
  registry.internal/releve-session-claude-code:vX.Y.Z
```

The last command prints the digest that `images.session.claudeCode`
takes. Claude Code's own terms apply to the image and to its use; see
[its legal page](https://code.claude.com/docs/en/legal-and-compliance).

### Pulling from a private registry

When the registry asks for a login, create a Secret holding a credential
that can only pull, its password or token read here from a file, in the
namespace the chart is installed in:

```bash
kubectl -n <namespace> create secret docker-registry registry-credential \
  --docker-server=registry.internal \
  --docker-username=<user> \
  "--docker-password=$(cat registry-token.txt)"
```

Then name it in the chart's values:

```yaml
imagePullSecrets:
  - name: registry-credential
```

Every session pod and every proxy pod gets the list. Kubernetes adds a
service account's own pull secrets only to pods that name none, so the
list has to hold every Secret the images need, including any set on the
namespace's `default` service account.

A registry credential configured on the nodes, in the container
runtime's settings, needs no value here, but it lets every namespace
with pods on those nodes pull the private image.

## Limits outside the chart

An agent acts on text it did not write, such as issues, dependencies and
web pages, and a session is built on the assumption that such text can
steer it. The push gate and the network policies limit what it reaches.
The limits below belong to the forge and the cluster, and the chart can
neither set nor check them. Set them before the first session.

### On the forge

- **Let the sessions' account push `agent/` branches only**, in every
  repository sessions work on: no other branch, no tag, no change to the
  branch rules, no administration rights. The push gate applies the same
  limit per session; the forge's own rule still holds if the gate's
  credential leaks. On Forgejo, create the `agent/**` rule before `**`:
  the older rule wins.
- **In the state repository and the memory store**, the account needs
  the branch named by `state.branch` and the `releve/` branches
  respectively, and nothing else.
- **Keep secrets away from workflows that run on `agent/` branches**, or
  have a person approve each job that uses them. A session can edit the
  workflow files of its own branch, so a branch filter inside a workflow
  file is no protection: the limit has to be a setting of the forge, such
  as secrets held in an environment that only protected branches can use.

### In the cluster

- **Give session volumes a StorageClass whose reclaim policy is
  `Delete`**, named by `storage.className`. `stop` deletes the claim and
  its volume; with `Retain`, the disk stays.
- **Prefer a class that enforces a claim's size.** Some provisioners keep
  volumes on the node's own disk without enforcing it, and a session's
  home directory can then fill that disk.
- **Encrypt the disks under that class and leave session volumes out of
  backups.** In a Claude Code session the volume holds the Claude login.
- **Bind `rbac.subjects` only to people you trust with the forge
  account.** Whoever can start a session can also exec into its pod, the
  push gate's container included.
- **Check that the network plugin covers a new pod from its start.**
  Some apply a policy a few seconds after the pod is ready, and its
  egress is open until then.
- **Record exec, attach and port-forward in the API server's audit log**,
  with [the rule below](#the-audit-rule).
- Log DNS queries from the sessions' namespace.
- Keep the sessions' `gate` container logs: each refused push is a line
  holding `gate: refused`, and the log goes with the pod.

#### The audit rule

In the API server's audit policy, the first rule that matches a request
applies. Put this one before any rule that drops reads:

```yaml
- level: Metadata
  resources:
    - group: ""
      resources: [pods/exec, pods/attach, pods/portforward]
```

It names no verb on purpose: over a websocket, these requests are
recorded with the verb `get`, so a rule limited to `create` misses them,
and an earlier rule that drops `get` hides them.

Set how long the log is kept in days, with `--audit-log-maxage`. With
`--audit-log-maxbackup`, a limit on the number of files, a busy API
server can rotate a session's entries away within hours.

### What remains open

- A session can send what it reads to any host its profile allows,
  Anthropic's API included. The proxy logs the requests, not their
  content.
- Cluster DNS answers sessions for every namespace's services and
  forwards other names, so queries can carry data out.
- The agent can connect to whatever `forge.egress` allows, without going
  through the push gate or the proxy. A network policy covers the whole
  pod, and the gate runs in the session's pod. The agent does not hold
  the forge account's credential, but it reaches what the forge serves
  without one and can sign in with any other credential it obtains, so
  it can send data there. Behind a shared ingress controller, the same
  holds for every site the controller serves. Neither the gate nor the
  proxy logs these connections. [The chart](#the-chart) says how to
  narrow the rule.
- `stop` logs Claude out, but whether that revokes the login on
  Anthropic's side is unverified. If a login may have been copied, or a
  session is logged out unexpectedly, revoke the login from the Claude
  account.

## The chart

Create the Secret that holds the forge account's token, read here from a
file:

```bash
kubectl -n <namespace> create secret generic releve-forge \
  --from-file=token=token.txt
```

For a GitHub App in place of a token, see
[the chart's README](../charts/releve/README.md#github-app).

Write the values. This is one opencode profile and one Claude Code
profile:

```yaml
images:
  session:
    claudeCode: registry.internal/releve-session-claude-code@sha256:<digest>

forge:
  url: https://forge.internal
  user: releve-agent
  egress:
    - to:
        - ipBlock:
            cidr: 192.0.2.10/32
      ports:
        - protocol: TCP
          port: 443

author:
  name: Ada Example
  email: ada@example.invalid
committer:
  name: releve-agent
  email: releve-agent@example.invalid

state:
  repository: team/state
memory:
  repository: team/memories

gatewayEgress:
  - to:
      - namespaceSelector:
          matchLabels:
            kubernetes.io/metadata.name: llm-gateway
    ports:
      - protocol: TCP
        port: 8080

rbac:
  subjects:
    - kind: Group
      name: releve-users
      apiGroup: rbac.authorization.k8s.io

profiles:
  opus:
    agent: claude-code
    model: direct
    interface: remote-control
    egress: [proxy.golang.org, sum.golang.org]
  qwen:
    agent: opencode
    model:
      gateway: http://agentgateway.llm-gateway.svc:8080
      name: local/qwen
    interface: opencode-web
    egress: [proxy.golang.org, sum.golang.org]
```

An opencode profile's `interface` is `opencode-web`, which `releve open`
reaches in a browser, or `terminal`, which runs opencode's own terminal
interface and is reached with `releve attach` alone:

```yaml
profiles:
  qwen:
    interface: terminal
```

Leave `releve attach` with tmux's detach keys, Ctrl-B then D. Quitting
opencode ends the tmux session; the container then restarts, and
opencode continues the same conversation.

A profile's `tools` names mise tools and versions, as a `mise.toml`'s
`[tools]` table does, with each version quoted:

```yaml
profiles:
  opus:
    tools:
      go: "1.27.4"
      aqua:mikefarah/yq: "4.54.3"
```

Each warm pod installs them on its session volume before it is claimed,
and a project's `mise install` then finds them there: a project that
names only these versions, exactly or by a prefix such as `"1.27"`,
downloads nothing at session start. The downloads go through the
profile's proxy, so their hosts must be in its `egress`. An install that
fails, or is stopped after five minutes, leaves a warning in the session
container's log, and the session's own `mise install` tries again.

`forge.egress` holds NetworkPolicy egress rules, added to the policy of
every session pod. The example is a forge outside the cluster, by
address. For a forge inside the cluster, select the pods that answer its
https address, and the port their container listens on:

```yaml
forge:
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: ingress
          podSelector:
            matchLabels:
              app.kubernetes.io/name: ingress-controller
      ports:
        - protocol: TCP
          port: 8443
```

When `forge.url` goes through an ingress controller, those are the
controller's pods; otherwise they are the forge's own. Network plugins
commonly apply a policy after a Service's address is translated to a
pod's, so a rule on the Service's address or port may match nothing.

Keep these rules as narrow as the forge allows, since the agent can use
them too: name the forge's https port, and its own addresses or pods
only. A rule that selects a shared ingress controller opens every site
behind it to the sessions. Give the forge a controller of its own, or
require a login on the other sites. On a private forge, turn off
anonymous access and open registration.

The other images need no value: a released chart names them by digest.
Every value is described in
[the chart's README](../charts/releve/README.md#values). Then install:

```bash
helm install releve oci://ghcr.io/aimd54/charts/releve \
  --version X.Y.Z -n <namespace> -f values.yaml
```

### Letting session users pause

`releve pause` ends a session's pod and keeps its volume; `releve resume`
starts it again. Both are off by default. They need two values, turned on
in two steps, a first installation included:

1. Install or upgrade with `pause.policy: true`. It installs an admission
   policy, for which Helm needs rights on `validatingadmissionpolicies`
   and `validatingadmissionpolicybindings`.
2. Check that the policy is in place, then upgrade with
   `pause.enabled: true`. It lets session users patch Sandboxes, which the policy limits
   to pausing and resuming.

The check needs both objects listed:

```bash
kubectl get validatingadmissionpolicy,validatingadmissionpolicybinding \
  releve-pause-<namespace>
```

Helm creates a Role before a policy. In one step, session users could
change a whole Sandbox until the policy takes effect, and for as long as it
is missing if its installation fails. A change made in that time stays in
the Sandbox.

`helm rollback` does both in one step: do not roll back from a revision
without the policy to one with `pause.enabled`, but upgrade in the two
steps above. After an install, upgrade or rollback that failed, run the
check again, and if either object is missing set `pause.enabled` to false.
To turn pausing off, or before uninstalling the chart, set `pause.enabled`
to false first, and `pause.policy` in the next upgrade.

A paused session keeps its volume, and with it the session's credentials.
It resumes with the images it started with: after an image fix, stop old
sessions and start new ones.

## Verifying the chart and the images

The release workflow signs the chart and each image keylessly, and
attests an SPDX SBOM to each image's digest. The `chart` asset of a
release holds the chart's reference by digest, and `images.yaml` the
images'. Check `images.yaml` with its bundle:

```bash
cosign verify-blob --bundle images.yaml.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  images.yaml
```

Then the chart, and each of `releve-gate`, `releve-proxy` and
`releve-session-opencode`, by digest:

```bash
cosign verify ghcr.io/aimd54/charts/releve@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

cosign verify ghcr.io/aimd54/releve-gate@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

cosign verify-attestation --type spdxjson \
  ghcr.io/aimd54/releve-gate@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Checking the installation

```bash
kubectl -n <namespace> get sandboxtemplates,sandboxwarmpools,pods
```

lists a template and a warm pool per profile, its proxy, and its warm
pods. In each warm pool's line, `READY` equals `DESIRED` once its pods
have started. If it does not, read the namespace's events:

```bash
kubectl -n <namespace> events
```

Read them early: by default, Agent Sandbox replaces a scheduled pod that
is not ready after 5 minutes, so the pod an event names may be gone, and
a pool that never fills can look like one that is still starting.

From a checkout on a pushed `agent/<topic>` branch,
`releve -n <namespace> start --profile <profile>` then claims a session.
