# ADR-0010: The first version works on code and tests

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

Building images or running containers inside a session needs a builder
or a runtime with its own isolation.

## Decision

The first version works on code and tests without containers. Images are
built by the forge's CI from a pushed branch.

## Alternatives

A shared BuildKit, which runs build steps outside the session's network
policy and lets sessions reach each other through its cache.

## Consequences

Builder profiles, running containers, virtual machines and cluster work
come later as profiles of their own.
