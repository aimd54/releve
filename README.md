# releve

releve runs coding-agent sessions in Kubernetes. Each session starts
from a profile that names the agent (Claude Code or opencode), the
model, the image and the hosts the session may reach, and works on one
branch. A project passes from one session to the next through its
pushed branch and a status file, so a change can be planned on one
model and implemented on another.

## Status

Under construction; no release has been published yet. A tag runs a
workflow that releases signed images, the chart by digest and the
binaries. The push gate, `releve-gate`, serves git to a session on
localhost, holds the forge credential, and forwards only the pushes
the session may make. The session image runs `session-init`, which
prepares the workspace through the gate and starts the agent in tmux.
The chart renders each profile into an Agent Sandbox template and warm
pool, behind an egress proxy of its own. The command-line tool,
`releve`, claims a session for a checkout's `agent/` branch, reaches it,
and stops it once its work is pushed.

See [docs/architecture.md](docs/architecture.md) for how the parts fit
together, and [docs/roadmap.md](docs/roadmap.md) for what comes next.

## Use

From a checkout on an `agent/<topic>` branch, with kubectl and a
context for the cluster where the chart is installed:

```sh
make build
bin/releve -n <namespace> start --profile <profile>
bin/releve list
bin/releve attach          # or open
bin/releve stop
```

A command without a session name acts on the session of the current
repository and branch.

## Install

Once a release exists, the chart installs from its OCI reference; its
defaults already name the images by digest:

```sh
helm install releve oci://ghcr.io/aimd54/charts/releve --version <v> \
  -n <namespace> -f values.yaml
```

The chart requires values for the forge, the state and memory
repositories, and more; the
[chart README](charts/releve/README.md) lists them.

Images and the chart are signed keylessly by the release workflow, and
each image has an SPDX SBOM attested to its digest. Images are
linux/amd64 only. To verify the chart, and then an image, by digest:

```sh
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

Each release also carries `checksums.txt` for the binaries and
`images.yaml`, which lists the image digests, each with a
`.sigstore.json` bundle; the `chart` asset holds the chart's reference.
To verify them:

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt

cosign verify-blob --bundle images.yaml.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/aimd54/releve/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  images.yaml
```

The images are `releve-gate`, `releve-proxy`,
`releve-session-claude-code` and `releve-session-opencode`.

## About

releve is an independent personal project, unaffiliated with any
company or organization. The name comes from the French *prendre la
relève*, to take over the next shift.

Claude and Claude Code are trademarks of Anthropic, PBC. Kubernetes is
a registered trademark of The Linux Foundation.

## Licence

Apache License 2.0; see [LICENSE](LICENSE).
