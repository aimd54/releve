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

The other images need no value: a released chart names them by digest.
Every value is described in
[the chart's README](../charts/releve/README.md#values). Then install:

```bash
helm install releve oci://ghcr.io/aimd54/charts/releve \
  --version X.Y.Z -n <namespace> -f values.yaml
```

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
pods. From a checkout on a pushed `agent/<topic>` branch,
`releve -n <namespace> start --profile <profile>` then claims a session.
