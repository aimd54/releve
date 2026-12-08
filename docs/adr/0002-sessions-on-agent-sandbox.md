# ADR-0002: A session is a fresh environment on Agent Sandbox

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

Each session needs a fresh, isolated environment with a volume that
survives a pod restart, and warm starts.

## Decision

A session is created by `start` and deleted by `stop`, as a
`SandboxClaim` of kubernetes-sigs/agent-sandbox on a warm pool per
profile. The claim carries the repository, branch, session and project
as pod annotations, read through a downward API file. Virtual machines
and Docker come later as other providers.

## Alternatives

kagent's `Harness`, which runs Claude Code headless behind a chat with
Anthropic or Bedrock only; a controller of our own.

## Consequences

A claim sets no `env`, which would cost the warm start. Warm pools use
`updateStrategy: Recreate` and `failedPodPolicy: Recreate`, or they hand
over stale pods and leave failed ones.
