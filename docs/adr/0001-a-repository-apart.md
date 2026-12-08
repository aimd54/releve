# ADR-0001: A repository apart from gellee

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

releve starts containers that run code, holds credentials and reaches
live sessions. gellee's server is read-only and cannot start or steer a
session (gellee ADR 0005 and 0007).

## Decision

releve is its own repository. gellee changes, through its own pull
requests, to carry continuity for any agent.

## Alternatives

Inside gellee, which would give a read-only tool a component that runs
code and holds credentials.

## Consequences

Two release cycles; releve pins a gellee release in its image.
