# ADR-0001: The agent is part of the profile

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

Claude Code turns Remote Control off when `ANTHROPIC_BASE_URL` points at
a host other than Anthropic's, and a local model may suit another agent
better. On one written plan, Claude Code and opencode both finished on a
local model; opencode used 43 % fewer input tokens.

## Decision

A profile names its agent: `claude-code` or `opencode` in the first
version. Nothing depends on Claude Code accepting a model other than
Anthropic's.

## Alternatives

Claude Code for every model, which loses steering on local models; one
agent of our own.

## Consequences

One image layer per agent; the handoff contract is written for both
agents.
