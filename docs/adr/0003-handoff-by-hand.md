# ADR-0003: Hand off by hand in the first version

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

The first use case plans a change with Claude Opus and implements it
with a local model on the same branch.

## Decision

A session ends with a pushed branch and gellee's `/handoff`; a person
starts the next session. Nothing in the first version assumes a person
starts it, so dispatch can reuse the same contract: the branch and the
status file.

## Alternatives

Dispatch by a session, or orchestration by Opus, from the start.

## Consequences

The status file's next action names the plan and the task to start from.
