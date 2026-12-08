# ADR-0004: The agent never holds a forge credential

- Status: accepted
- Date: 2026-12-08
- Deciders: aimd54

## Context

The agent runs on text it did not write and is assumed steerable by it.
A forge token in its container would let it push anywhere the token
reaches.

## Decision

One forge account serves every session, allowed to push `agent/`
branches only. Its credential is mounted only into a push gate, a second
container in the session pod running as another user. The gate serves
`git http-backend` on localhost over a full mirror of each repository,
refetched from the forge on every ref advertisement. Its `pre-receive`
hook accepts a fast-forward to the session's branch; a fast-forward to
the state repository's main branch whose commits touch only the session
project's status file and private files, with no merge commit; and a
fast-forward to the memory store's `releve/<session>` branch. It then
forwards the push to the forge with `--atomic`. A refusal from either
side reaches the client with its reason.

## Alternatives

A proxy of git's smart protocol, measured against Forgejo: it let
a forced push and another project's state paths through, since a pushed
pack is thin and cannot be read without the repository's objects. A
token per session scoped by the forge alone, which cannot express the
state repository's path rule.

## Consequences

The mirror needs `uploadpack.allowFilter`, or a partial clone silently
becomes full. The forge URL is kept under no remote, so forwarding from
the quarantine updates no local ref. The forge enforces the `agent/`
limit on its side as well; on Forgejo the `agent/**` branch rule must be
created before `**`, since glob rules are ordered by creation time in
seconds. Memories reach the store's main branch only when a person
merges the session's branch.
