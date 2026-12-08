# ADR-0005: No server of our own in the first version

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

Agent Sandbox's controller reconciles claims, and Kubernetes RBAC can
authorize who creates them.

## Decision

No service of our own in the first version. The CLI creates claims
through the user's cluster credentials. A service appears with
dispatch, as an A2A endpoint that creates the same claims.

## Alternatives

An API server in front of the cluster.

## Consequences

Whoever holds the session Role can exec into session pods, and is
trusted with what they hold.
