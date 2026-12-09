# ADR-0006: The command-line tool drives kubectl

- Status: accepted
- Date: 2026-12-09
- Deciders: aimd54

## Context

The command-line tool creates and deletes claims, reads pods, execs
into them on the user's terminal and port-forwards to them, all with
the user's kubectl configuration. The module has no dependencies.

## Decision

The tool runs `kubectl`: JSON in and out for the API, and the user's
terminal handed to `kubectl exec -it` and `kubectl port-forward`. What
must be checked inside a session pod is done by `session-init`
subcommands that print a JSON report and exit 0 once it is printed,
since kubectl exits 1 both for its own failures and for a remote exit
status of 1.

## Alternatives

client-go, with a dynamic client for claims, remotecommand for exec
with a terminal and SPDY for port-forward: no external binary, at the
cost of about a hundred indirect modules and terminal handling written
here.

## Consequences

kubectl must be installed where the tool runs; `mise.toml` pins it for
development. The tool's own tests replace kubectl with a fake, and the
end to end tests on kind run the real one.
