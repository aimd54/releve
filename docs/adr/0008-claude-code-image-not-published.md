# ADR-0008: The Claude Code image is built by each installation

- Status: accepted
- Date: 2026-12-16
- Deciders: aimd54

## Context

ADR-0007 releases every image from the tag workflow. The session image
for Claude Code holds Claude Code's binary. Its package is marked "All
rights reserved", with use subject to Anthropic's legal agreements, and
neither the package nor those agreements grant a right to redistribute
the binary. opencode and mise, in the other session image, are under the
MIT licence.

## Decision

The release workflow publishes the push gate, the egress proxy and the
opencode session image. It does not publish the Claude Code session
image: each installation builds the `claude-code` target of
`images/session/Dockerfile` and pushes it to a private registry of its
own. The released chart leaves `images.session.claudeCode` empty.

This replaces, in ADR-0007, the release of every image and the chart
defaults that name all of them. The rest of ADR-0007 stands.

## Alternatives

Publishing the image with Claude Code in it: a public copy of software
whose licence does not allow for one.

Installing Claude Code when the session starts: sessions would need
npm's registry in every allowlist, each start would download the binary,
and the image's digest would no longer fix the agent's version.

## Consequences

A Claude Code profile needs an image built by its installation; the
chart refuses to render the profile without one. That image carries no
signature or SBOM from this project.

CI builds and checks the Claude Code target and does not push it.
