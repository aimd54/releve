# ADR-0006: Claude on the subscription, other models through agentgateway

- Status: accepted
- Date: 2026-12-07
- Deciders: aimd54

## Context

Remote Control needs Claude Code logged in to a claude.ai subscription
and talking to Anthropic. An API key gives up the subscription and
Remote Control, and a subscription token injected by a gateway comes
close to what Anthropic's terms forbid.

## Decision

Claude profiles reach Anthropic directly; each Claude session logs in by
hand when it starts, and the login lives on the session volume. Every
other model goes through agentgateway, which holds any provider keys.

## Alternatives

Anthropic through the gateway; a long-lived `claude setup-token` token,
which is inference-only and refused by Remote Control.

## Consequences

A session started without a person cannot be a Claude Remote Control
session. A credentials file serves one pod: a refresh revokes the
previous access token, so it is never copied.
