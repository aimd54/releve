# Architecture decision records

Each record follows the same template: Status, Date, Deciders; Context;
Decision; Alternatives; Consequences. A record is fixed once merged and
changes only through a new record superseding it.

| Record | Title | Status |
|---|---|---|
| [0001](0001-agent-in-the-profile.md) | The agent is part of the profile | accepted |
| [0002](0002-sessions-on-agent-sandbox.md) | A session is a fresh environment on Agent Sandbox | accepted |
| [0003](0003-model-access.md) | Claude on the subscription, other models through agentgateway | accepted |
| [0004](0004-push-gate.md) | The agent never holds a forge credential | accepted |
| [0005](0005-egress-proxy.md) | No direct internet from a session | accepted |
| [0006](0006-cli-drives-kubectl.md) | The command-line tool drives kubectl | accepted |
| [0007](0007-signed-releases.md) | Releases are signed by the tag workflow, and the gate mints GitHub App tokens | accepted, superseded in part by 0008 |
| [0008](0008-claude-code-image-not-published.md) | The Claude Code image is built by each installation | accepted |
| [0009](0009-pause-under-an-admission-policy.md) | Session users pause Sandboxes under an admission policy | accepted |
