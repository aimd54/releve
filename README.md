# releve

releve runs coding-agent sessions in Kubernetes. Each session starts
from a profile that names the agent (Claude Code or opencode), the
model, the image and the hosts the session may reach, and works on one
branch. A project passes from one session to the next through its
pushed branch and a status file, so a change can be planned on one
model and implemented on another.

## Status

Under construction; there is no release. The push gate,
`releve-gate`, serves git to a session on localhost, holds the forge
credential, and forwards only the pushes the session may make. The
session image runs `session-init`, which prepares the workspace
through the gate and starts the agent in tmux. The chart renders each
profile into an Agent Sandbox template and warm pool, behind an egress
proxy of its own. The command-line tool is not written yet.

See [docs/architecture.md](docs/architecture.md) for how the parts fit
together, and [docs/roadmap.md](docs/roadmap.md) for what comes next.

## About

releve is an independent personal project, unaffiliated with any
company or organization. The name comes from the French *prendre la
relève*, to take over the next shift.

Claude and Claude Code are trademarks of Anthropic, PBC. Kubernetes is
a registered trademark of The Linux Foundation.

## Licence

Apache License 2.0; see [LICENSE](LICENSE).
