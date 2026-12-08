# ADR-0007: Public from the first commit

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

A public repository gets CodeQL and Scorecard for free, and a later
migration from private to public risks publishing history that was never
checked.

## Decision

The repository is public on GitHub from its first commit. Values that
belong to one installation live in a private deployment repository.
gellee's publication gate (root guard, metadata, a private deny-list,
gitleaks) checks every push, as a `pre-push` hook and in CI.

## Alternatives

Private first, published later.

## Consequences

Commits are signed off, in UTC, from the maintainer's no-reply identity.
A review scrubs the tree and history before the first push.
