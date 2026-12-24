# Architecture

| Piece | What it is | What it does |
| --- | --- | --- |
| Profile | Helm values | Names the agent, the model endpoint, the image, resources, secrets, the interface and the egress allowlist |
| Session image | Signed OCI image | A base (git, tmux, mise, gellee) and one layer per agent |
| Push gate | Container in the session pod, its own image | Holds the forge credential and serves git on localhost, forwarding only the fetches and pushes the session may make |
| Egress proxy | Smokescreen, one Deployment per profile in the session namespace | HTTP CONNECT with the profile's host allowlist, the sessions' way to every host but the forge and the model gateway |
| `session-init` | Program in the image, the container's entrypoint | Waits for the claim's annotations, prepares the workspace, runs gellee's session start, starts the agent and its interface in tmux |
| Chart | Helm chart | Renders each profile into an Agent Sandbox `SandboxTemplate` with its network policy, and a `SandboxWarmPool` |
| CLI | Go binary, `releve` | `start`, `list`, `login`, `attach`, `open`, `stop`, through kubectl and the user's kubectl configuration |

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
  opens a browser signed in to it. No ingress until an authenticated
  route for a mobile client is added.
- Any session can be reached with `attach`, the tmux terminal. A profile
  whose interface is `terminal`, for either agent, has no other.

releve runs no server of its own: the CLI creates claims with the
user's cluster credentials, and Agent Sandbox's controller reconciles
them. Whoever holds the session Role can exec into every session pod,
and is trusted with what those pods hold.

## Push gate

`releve-gate` runs in the session pod beside the agent, as another
user, with the forge credential mounted only into its container. It
listens on a loopback address and serves three repositories: the
session's, the state repository and the memory store. It serves
nothing until the pod's annotations name the session.

A forge behind a private CA is trusted through `forge.caConfigMap`: the
gate's container mounts that ConfigMap's key read-only and git reads it
through `GIT_SSL_CAINFO`; the agent's container gets neither.

git's processes, the mirror's fetch and the hook's push alike, receive
`PATH`, `HOME` and `GIT_SSL_CAINFO` from the gate's environment and no
other variable of it.

On every ref advertisement it fetches the repository's branches and
tags from the forge into a bare mirror. A push lands in the mirror's
quarantine; the `pre-receive` hook checks each command and its commits,
then forwards the push to the forge with `git push --atomic`. The
mirror's refs move only when the forge accepted.

Each mirror runs the gate's hooks and checks pushed objects with
`receive.fsckObjects`, refusing tree entries named `.`, `..` or `.git`
in any case. The gate writes these settings when it creates a mirror
and, at start, into every mirror already on its volume. The path rule
for the state repository refuses the same entries on its own, along
with the spellings NTFS or HFS+ resolve to `.git`: the short name
`git~1`, trailing dots and spaces, a `:stream` suffix and the code
points HFS+ ignores.

A push holds its repository's mirror: a ref advertisement for that
repository waits until the push ends, so its fetch cannot move a ref
the push is about to update. Once the forge accepts, the hook says so
to the client. A mirror that then fails to record the push reports its
own error after that line, and the next ref advertisement brings it
level with the forge.

A client that stops sending in the middle of a request and stays
connected has five minutes: the gate then ends the request's body there.
A push whose pack is incomplete is refused and frees the mirror; one the
gate has in full goes on, however long the forge takes to answer. A
client that is slow but sending goes on too.

A fetch or a push ends when the forge has sent and taken nothing for
`GATE_STALL_TIMEOUT`, one minute by default; one that is slow but moving
goes on. A fetch that has started goes on when its client leaves, so the
next client finds the mirror up to date; a client that leaves while it
waits for the mirror starts none. The forge may have taken a push it did
not confirm, so the refusal tells the client to fetch before pushing
again.

A forge that buffers its responses counts as silent while it works on a
push, its hooks included. Forgejo does: it holds git's response until
about 4 KB have gathered or the push ends, so neither the lines a hook
prints nor the keepalives git sends every five seconds reach the gate
in time. Measured on 2026-12-22 with git pushing straight to Forgejo
17.0.4, over plain HTTP on one machine:

| Push | Forge's response |
| --- | --- |
| one commit, no added hook | after 0.3 s |
| one commit, a 21 s hook, `pre-receive` or `post-receive`, printing a line every 3 s or nothing | nothing for 21 s, then all of it at once |
| one commit, a 21 s `pre-receive` hook printing 1 KB every 3 s | 4 KB after 9 s, the rest after 21 s |
| 165 MB of history, 314,000 objects, no added hook | first bytes 13 s after the upload ended, the rest 11 s later |

Through the gate with the timeout at 10 s, a push met by a 21 s hook
that printed little or nothing ended after 16 s: git's HTTP library
averages the transfer rate over a few seconds, so a push ends some
seconds after the timeout.
Forgejo then stopped its side of the push. It had not moved the ref when
the hook was a `pre-receive`, and had moved it when it was a
`post-receive`; the mirror's ref had not moved in either case, and the
next fetch through the gate brought it level. With the timeout at 40 s,
pushes met by silent 21 s hooks succeeded. With the default, a push met
by a silent 45 s `pre-receive` hook succeeded and one met by a 90 s hook
ended after 66 s.

The default of one minute fits a Forgejo without added hooks, and one
whose hooks together end within about 45 seconds. For slower hooks, set the
timeout above the longest time the forge works on a push once it has the
objects, with a margin; output from the hook does not replace that. The
chart sets `GATE_STALL_TIMEOUT` from `forge.stallTimeout`; left empty,
its gates run with the default.

git gets the forge credential from a helper, the gate's own binary
started as `releve-credential`, which reads the credential's file when
git asks. The helper is configured for the forge's URL only, and the
environment and arguments of git's processes hold the file's path, never
the credential.

| Repository | Ref accepted | Commits |
| --- | --- | --- |
| the session's | `refs/heads/<session branch>`, under `agent/` | fast-forward |
| state | `refs/heads/main` | fast-forward, no merge commit, paths only `<project>.md` and `private/<project>/` |
| memories | `refs/heads/releve/<session>` | fast-forward |

Deletions are refused everywhere, and any other repository gets HTTP
403.

The gate's container logs each push the hook refuses, the forge's
refusals included, and each request for another repository, as one line:
`gate: refused a push to <repository>: "<reason>"`. The session chooses
the ref and path names in the reason, so it is quoted, and cut past 800
bytes. The hook reports to the server through a named pipe in the hooks
directory before it answers the client. Objects that
`receive.fsckObjects` rejects never reach the hook: the client alone
sees that reason.

With `forge.githubApp` set, the gate holds a GitHub App's private key
and mints an installation token per session, limited to the session's
three repositories and renewed ten minutes before it expires. The app
must be installed on the account that owns the configured state and
memory repositories; the gate refuses a session repository whose owner
differs from that owner, and it does not check that the installation's
account matches it.

### What a first fetch costs

The first ref advertisement for a repository waits until its mirror is
complete. The mirror lives in the pod's `gate-data` emptyDir, which is
the node's ephemeral storage and not the session volume: a new pod
fetches it again, and nothing of it counts against `storage.size`.
`storage.mirrorSize`, 10Gi by default, limits that emptyDir: the kubelet
evicts a pod that goes over. A fetch that fails leaves no partial pack
behind, and a gate that restarts clears what a killed one left. The
gate's container has a memory limit of 1Gi and no CPU limit.

`storage.scratchSize`, 10Gi by default, is the session container's
ephemeral-storage limit: the kubelet evicts a session whose files on the
node's disk go over it. The home directory is on the session volume and
does not count. The kubelet applies ephemeral-storage limits twice. It compares a
container's writable layer and logs with that container's limit, and the
whole pod, its disk-backed emptyDirs included, with the sum of the
limits its containers set. A limit on the session container alone would
therefore hold the mirrors to it as well, so the gate's container has a
limit equal to `storage.mirrorSize`, and the pod's total is the two
sizes together. The gate's logs and its `/tmp` count toward that total.
On a node that keeps container images on a separate filesystem the
kubelet leaves the writable layer out of the container's check, and only
the pod's total applies to it.

These limits are not quotas. The kubelet measures use periodically and
counts the bytes of the files it can see: not a deleted file a process
still holds open, and not the number of files. Against code that sets out
to fill the disk, the node's own eviction thresholds remain the
protection. A home directory on a volume whose provisioner keeps it on
the node without enforcing its size can fill that disk too.

The container's termination log is a file the kubelet keeps on the node's
disk and leaves out of its count. The chart puts it in `/root`, which the
session images close to user 1000; an image set by a profile has to do
the same.

Both containers request zero ephemeral storage. Without that, the API
server would set each request to its limit, and a session pod would only
fit a node with 20Gi to reserve.

Measured on 2026-12-22 with the gate's image as built from this
repository (git 2.56.1), 1Gi of memory and no swap, on a 32-CPU amd64
machine that was also running other work (load average 12 to 43), three
runs each on an empty mirror. The forge was a local plain HTTP server,
so the times hold git's work on both sides and no network time:

| | git/git | kubernetes/kubernetes |
| --- | --- | --- |
| Branches and tags | 1031 | 1329 |
| First ref advertisement | 30, 31, 33 s | 95, 98, 145 s |
| Mirror, peak during the fetch | 333 MiB | 1386 MiB |
| Mirror, final | 330 MiB | 1381 MiB |
| Gate's peak anonymous memory, fetching | 208 MiB | 384 MiB |
| Gate's peak anonymous memory, serving the session's clone | 241 MiB | 451 MiB |
| Session's partial clone, after the mirror | 18 s | 30 to 41 s |
| Session's checkout | 4 s | 9 to 12 s |
| Workspace on the session volume | 196 MiB | 681 MiB |

The page cache fills the rest of the memory limit and the kernel
reclaims it; no process was killed for memory. The 145 s run is the one
that met the highest load. For the network, one `git clone --mirror`
over the internet, pull request refs included, took 40 s for git/git
(617 MiB) and 190 s for kubernetes/kubernetes (3.8 GiB), about 20 MiB/s
with the local work included. At that rate the transfer of the larger
mirror would add about a minute.

The chart's defaults hold at this size: memory peaks under half its
limit, the workspace takes 7% of the default 10Gi volume, and the gate
sets no total time limit on a fetch. A node needs free ephemeral storage
for one mirror per repository in each session.

The session's checkouts ran with git's `http.postBuffer` at 8 MiB.

## Session start

`session-init` is the session container's entrypoint, under tini. On
every start of the pod it:

1. when the profile names tools, installs them with
   `mise install <name>@<version>...` into mise's data directory on the
   session volume, so that a warm pod holds them before its claim. It
   stops the install after five minutes; a failure or a stop is a
   warning. Then it waits until the pod's annotations name the session;
2. writes the global git configuration on the session volume: the user
   as author, the forge account as committer, no signing, a
   `commit-msg` hook that gives the user's own commits their sign-off
   once, adds none to a commit by another author, and drops one by the
   committer, and the forge's URLs rewritten to the push gate;
3. makes a partial clone of the session's branch through the gate under
   `~/projects/<project>`, or keeps the workspace a previous start left;
   a branch the forge does not have starts from the default branch;
4. when the profile names a state repository, clones gellee's state
   repository, or brings it up to date, and links the project's private
   files into the workspace; with a memory store, clones it and, on the
   clone's first start, joins it with `gellee memories adopt --apply`:
   the store's rules file becomes `~/.claude/CLAUDE.md`, the project's
   memories reach Claude's memory directory, and the join is pushed to
   `releve/<session>`, the machine named `releve-<session>`;
5. sets up the agent: for Claude Code, the first-run state and, with a
   state repository, gellee's hooks and its `/handoff` skill, with the
   store, branch and machine in their environment; for opencode, its
   configuration, with the model gateway as its only provider: a policy
   denies every other provider, opencode's built-in free models
   included, so a default model that cannot load falls back within the
   gateway and never outside it; then the same skill, gellee's plugin,
   which reads the project's status once per opencode session and adds
   it to the system prompt of each of the agent's requests, so a status
   changed later shows in the next session; and, for the web interface,
   a server password generated once, in
   `~/.config/releve/opencode-password`;
6. runs `mise install` when the project has any configuration file
   mise reads from its root: a `.tool-versions`, a `mise.toml` or
   `.mise.toml`, a `.config/mise.toml`, a `.config/mise/mise.toml`, a
   `config.toml` in `.config/mise/`, `.mise/` or `mise/`, a file in
   one of their `conf.d/` directories, or the `.local.toml` form of any
   of these. It trusts each file it finds first. Versions installed at
   step 1 that the project names, exactly or by prefix, are not
   downloaded again;
7. for Claude Code, waits for a login, then continues the workspace's
   last conversation if there is one;
8. starts the agent in the tmux session `releve`, and exits with an
   error when that session ends, so that the pod restarts it. For the
   web interface the agent is `opencode serve`, which gets its password
   as `OPENCODE_PASSWORD`; the variable is then removed from
   tmux's global environment so that later tmux windows do not inherit
   it. The tmux server's process environment and `opencode serve`'s own
   keep the variable, so the agent and its tools can still read the
   password. For the terminal it is `opencode --standalone --continue`,
   which continues the workspace's last conversation if there is one.
   opencode's terminal interface is a client of a server in every mode:
   with `--standalone` that server is its own child, on a random port of
   127.0.0.1, behind a password opencode makes for each run and passes
   to it, and it ends with the interface. Without the flag it would be a
   background service that outlives the tmux session. releve neither
   knows that port nor forwards to it.

On SIGTERM or SIGINT it stops tmux and exits 0.

`session-init` writes `~/.claude.json` at steps 5 and 7, while
`claude auth login` may be writing it: `start` runs the login as soon
as the session container runs, and the login saves the file both
before and after it writes the credentials file that step 7 waits for,
the account's roles among the later saves. Claude Code saves the file
under a lock, the directory `~/.claude.json.lock` made with `mkdir`: it
reads the file again under the lock, applies its change, writes a
temporary file and renames it over `~/.claude.json`. A lock older than
10 seconds counts as abandoned, and its holder touches it every 5
seconds. `session-init` takes the same lock for its own read, change
and rename, so neither process writes over a change the other made
between its read and its rename. It waits up to 30 seconds for the
lock and takes over one that is abandoned.

With a state repository, the agent's environment sets
`GELLEE_COLLECT=off`. `/handoff` runs `gellee collect`, which commits
usage and git summaries to the state repository, outside the paths the
push gate accepts for the project; turned off, it writes nothing.

`session-init flush`, which `releve stop` runs, delivers the memories to
`releve/<session>` and the private files to the state repository. Both
`gellee memories adopt` and `gellee flush` are given the store, the
state repository, the projects root, Claude's directory, the machine and
the branch as flags, so neither falls back to an environment variable.

| Variable | Meaning | Default |
| --- | --- | --- |
| `RELEVE_ANNOTATIONS` | The pod's downward API annotations file | required |
| `RELEVE_AGENT` | `claude-code` or `opencode` | required |
| `RELEVE_INTERFACE` | `remote-control` or `terminal` for Claude Code, `opencode-web` or `terminal` for opencode | required |
| `RELEVE_FORGE_URL` | The forge's base URL | required |
| `RELEVE_GATE_URL` | The push gate's base URL, `http` only (the bats suite's build, tag `testgate`, also accepts `file:`) | `http://127.0.0.1:8099` |
| `RELEVE_STATE_REPO`, `RELEVE_STATE_BRANCH` | gellee's state repository, `owner/name`, and its branch | none, `main` |
| `RELEVE_MEMORY_REPO` | The memory store, `owner/name`; needs `RELEVE_STATE_REPO` | none |
| `RELEVE_AUTHOR_NAME`, `RELEVE_AUTHOR_EMAIL` | The author of the session's commits | required |
| `RELEVE_COMMITTER_NAME`, `RELEVE_COMMITTER_EMAIL` | Their committer, the forge account | required |
| `RELEVE_MODEL_GATEWAY`, `RELEVE_MODEL_NAME` | opencode: the OpenAI-compatible base URL and the model's id there | required for opencode |
| `RELEVE_MODEL_CONTEXT`, `RELEVE_MODEL_OUTPUT` | opencode: the model's limits, in tokens | 131072, 16384 |
| `RELEVE_OPENCODE_PORT` | `opencode serve`'s port on 127.0.0.1, for the web interface | 4096 |
| `RELEVE_GELLEE_DIR` | gellee's `bin`, `lib` and `skills` | `/opt/gellee`, set by the image |
| `RELEVE_TOOLS` | mise tools to install before the claim, `name@version` separated by spaces, from the profile's `tools` | none |
| `RELEVE_POLL` | Interval between checks while waiting | `1s` |

## Chart

`charts/releve` renders each profile in its values into an Agent
Sandbox `SandboxTemplate` and a `SandboxWarmPool`, both named after the
profile. A session pod has two containers:

| Container | Runs | Mounts |
| --- | --- | --- |
| `session` | `session-init` and the agent, as user 1000 | the session volume as HOME (`/home/session`), the claim's annotations at `/etc/releve/annotations`, the profile's Secrets under `/run/releve/secrets/` |
| `gate` | the push gate, a native sidecar, as user 65532 | the forge credential at `/etc/releve-gate/credential/credential`, the forge's CA at `/etc/releve-gate/forge-ca/ca.crt` when `forge.caConfigMap` names one, the same annotations file |

Neither gets a service account token, and both run under the
restricted Pod Security Standard. The template's network policy closes
ingress and allows egress to cluster DNS, the forge, agentgateway for
the profiles whose model goes through it, and the profile's own proxy
on port 3128; the session's proxy variables point there, and `NO_PROXY`
keeps the gate and cluster services off it.

Each profile gets its own Smokescreen, `releve-proxy-<profile>`. The
profile's allowlist is its ACL's default rule, with Anthropic's API and
login hosts added for Claude Code. Its network policy admits that
profile's session pods only and lets it reach cluster DNS and TCP 443
outside private, CGNAT, link-local and loopback ranges, so plain HTTP
and other ports stop at the proxy.

The Role `releve-session-user` lets the people who run sessions create,
read and delete claims, read pods, and exec and port-forward into them;
it grants nothing on Secrets, templates or warm pools. With
`pause.enabled` it also grants `get` and `patch` on Sandboxes, which the
admission policy `releve-pause-<namespace>` limits to
`spec.operatingMode` of a claimed Sandbox
([ADR 0009](adr/0009-pause-under-an-admission-policy.md)). A default-deny
policy covers the rest of the namespace. The values are described in
[charts/releve/README.md](../charts/releve/README.md).

## Releases

A tag `v*` runs `.github/workflows/release.yml`. Its first job lets the
tag through only if the commit is reachable from `main` and the latest
run of `ci.yml` triggered by push on that exact commit concluded
successfully; a run started again by hand through `workflow_dispatch`
is not accepted. Another job refuses a tag whose GitHub release is
already published, and each job that pushes repeats that check before
it does anything else. The images job then builds the gate, the proxy
and the opencode session image for linux/amd64, pushes them to
`ghcr.io/aimd54`, signs each digest keylessly with the workflow's
identity and attests an SPDX SBOM to it. Each installation builds the
Claude Code session image itself
([ADR 0008](adr/0008-claude-code-image-not-published.md)). The chart job
packages the chart with the three images by digest as its defaults,
pushes it to `ghcr.io/aimd54/charts`, and
signs its digest and `images.yaml`, which lists the digests. The last
job runs goreleaser for the command-line binaries, signs
`checksums.txt`, and creates the GitHub release as a draft that it
publishes once the image digests and the chart's reference are
attached.

A deployment pins a release by installing the chart at a version, or at
its digest: the images the chart names are digests, so a tag moved
afterwards changes nothing. `make test-release` runs the same scripts
against a local `registry:2` with a key pair made for the run. That
registry has no referrers API, so cosign stores signatures and
attestations under the tag `sha256-<hex>`, and the test verifies by
digest. It also checks that an unsigned image, another key and a
missing SBOM are each refused, and runs goreleaser against a fake
GitHub API that holds a draft for the tag, as a failed run leaves one.
The decision is in
[ADR 0007](adr/0007-signed-releases.md). How to cut a release, and how
to finish or abandon one that failed part way, is in
[releasing.md](releasing.md).

## Command-line tool

`releve` drives kubectl with the user's kubectl configuration
([ADR 0006](adr/0006-cli-drives-kubectl.md)), in `RELEVE_NAMESPACE` or
the context's namespace. A command given no session name acts on the
session of the current checkout's repository and branch.

`start --profile <name>` takes the repository from `origin` and the
current branch, or `--branch`, and the gellee project from the main
working tree's parent directory and name, or `--project`. It refuses a
branch outside `agent/`. The claim it creates names the profile's warm
pool and carries the repository, the branch, the session's name and
the project as annotations, on the claim and on its pod; it sets no
`env`, which would force a cold start. A label on the claim holds the
guard key, a hash of the repository and the branch, and `start` refuses
while a claim with that key exists. The claim's name, which is the
session's, is the repository's name and the branch's topic followed by
8 hex digits of the key: the same for one branch, so the API server
also refuses a second claim made at the same moment. `start` waits for
the claim to be ready and for the pod's session container to run, then,
in a Claude session, runs `claude auth login` in the pod on the user's
terminal; `login` runs it again.

The pod is found by the controller's `agents.x-k8s.io/claim-uid` label,
and its agent and interface by the template's annotations. `attach`
opens the agent's tmux session; `open` waits until `opencode serve`
answers in the pod, for up to `--timeout`, then port-forwards to it and
prints its address and password and the session's checkout, or
prints a Claude session's Remote Control link; on a session whose
interface is the terminal it fails and names `attach`. The address
carries the password as `auth_token`, which opencode's web app reads and
removes from the address bar. `list` shows every session with its
profile, branch, age and whether its work is pushed.

What needs the pod's own paths runs as a `session-init` subcommand
through `kubectl exec`, printing a JSON report:

| Subcommand | Reports |
| --- | --- |
| `check` | after fetching `origin` with pruning: changed and untracked paths, commits that no `origin` branch holds, stashes |
| `flush` | `gellee flush --json` for the session's project: each store delivered, its last push time, commits not pushed |
| `logout` | `claude auth logout`, and the credentials file removed and checked gone |
| `password` | `opencode serve`'s user, password and port, the session's checkout, and whether the server is still starting; for the terminal interface, an error that names `attach` |
| `link` | the last Remote Control link in the agent's terminal |

`stop` refuses while `check` reports anything to lose or cannot run,
and while `flush` does not show every configured store delivered with
a recorded push time; `--force` turns both into warnings. It then logs a
Claude session out and deletes the claim; the sandbox, the pod and the
volume follow through owner references.

`pause` sets the operating mode of the claim's Sandbox to `Suspended` and
waits for the Sandbox to report its pod gone; the claim reads suspended
earlier, while the pod is in its grace period. It does not check for
unpushed work, since the session volume stays. Running processes end, and
what is outside that volume is lost, the push gate's mirror included: the
gate fetches it again. `resume` sets the mode back and waits as `start`
does. The new pod is made from the Sandbox's own copy of the template, so
it keeps the images the session started with. `stop` refuses a paused
session, whose work it cannot check, unless `--force`.

`make test-e2e` runs a session's lifecycle on kind with no model: a
local registry, Agent Sandbox, Forgejo on https behind a CA made for
the run, the chart with a stub agent, and `releve start`, `open`,
`pause`, `resume` and `stop` against them; then a second profile, on the
terminal interface, through `start`, `attach` and `stop`. CI runs it on
every code change.

The same run checks the session's confinement: no forge credential and
no service account token in the agent's container; the push gate's
refusals, with every branch on the forge unchanged after each; the
forge's own refusal of the account outside `agent/`; direct egress
timing out where a control pod outside any policy gets through; the
proxy taking a listed host and refusing the rest; a session user's
rules matching the Role; and flush rebasing the state repository
through the gate.

Each check prints its own line, `ok`, `FAIL` or `skip` with a reason,
and the run ends with the counts and the names of the skipped checks;
it fails when any check failed. The control pod probes the internet
targets once: where outbound traffic is restricted, a check whose
target it does not reach is skipped by name and the rest still run.
CI sets `RELEVE_E2E_NO_SKIP=1`, which fails the run on any skip.
