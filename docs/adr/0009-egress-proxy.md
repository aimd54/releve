# ADR-0009: No direct internet from a session

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

A session needs Anthropic, package registries and download hosts, and
nothing else on the internet or the private network.

## Decision

Sessions have no direct internet. Egress goes through Smokescreen, one
instance per profile with the profile's host allowlist, reached through
`HTTPS_PROXY`. Network policies admit cluster DNS, the forge (for the
gate), agentgateway and the proxy; the proxy's own policy allows TCP 443
outside private ranges.

## Alternatives

Per-namespace egress rules by IP, which cannot follow names; a proxy
that terminates TLS.

## Consequences

An allowlisted host remains a channel out, and cluster DNS can carry
data; both are logged. Allowlists hold names only: the chart rejects IP
literals.
