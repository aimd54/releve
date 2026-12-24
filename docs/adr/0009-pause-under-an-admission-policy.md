# ADR-0009: Session users pause Sandboxes under an admission policy

- Status: accepted
- Date: 2026-12-24
- Deciders: aimd54

## Context

A session holds its compute until it is stopped. Agent Sandbox pauses a
Sandbox through `spec.operatingMode`: the pod ends and the volume stays.
A claim has no such field, and session users had no right on Sandboxes.
RBAC grants a patch of a whole object, and a Sandbox's pod template can
mount any Secret of the namespace or leave the push gate out.

## Decision

The chart's Role grants session users `get` and `patch` on Sandboxes when
`pause.enabled` is set. A `ValidatingAdmissionPolicy`, bound to the
release's namespace, refuses every change but `spec.operatingMode` of a
Sandbox that a claim owns. Of the metadata, it leaves out what the API
server writes on each update. It applies to callers without the `update`
verb, which the controller and administrators hold.

Both are off by default, and the chart does not render the right without
the policy.

## Alternatives

A controller that pauses on request, under its own account: session users
keep their rights as they are, at the cost of a component to run, with an
image and privileges of its own.

Leaving it to administrators: nothing to install, but the people who run
sessions could not free their own compute.

## Consequences

The policy is a security boundary. An installation that removes it and
keeps the Role lets session users read the namespace's Secrets through a
pod. The chart's cluster test checks each refusal, and that the same
change passes once the policy's binding is gone.

Installing the policy needs rights on cluster-scoped objects. Helm creates
a Role before a policy, so `pause.policy` is turned on in one install or
upgrade and `pause.enabled` in the next. A rollback that restores both at
once opens the same gap, which the chart cannot refuse.

Any session user can pause any session of the namespace, as they can
already delete it.
