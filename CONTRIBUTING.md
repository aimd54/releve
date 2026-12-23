# Contributing to releve

## Commits

- Sign off every commit (`git commit -s`): the Developer Certificate of
  Origin, <https://developercertificate.org/>.
- Conventional Commits, scoped by area: `feat(gate): ...`,
  `fix(session): ...`, `build: ...`, `ci: ...`, `docs(adr): ...`.
- Linear history: rebase, never merge.
- `make check` passes on every commit.
- Run `make hooks` once in a clone: the publication gate then checks
  every push to this repository.
- Values that belong to one installation (hosts, accounts, allowlists)
  stay out of this repository; they live in the installation's own
  private deployment repository.

## Layout

- `cmd/releve-gate`: the push gate's binary.
- `internal/`: the Go packages, one concern each. `internal/session`
  reads a session's identity from its pod's annotations, and
  `internal/gate` is the push gate.
- `images/`: container images.
- `ci/`: the publication gate and its hook.
- `docs/adr/`: decision records; `docs/architecture.md`: how the parts
  fit together.

## Building and testing

- `make check` runs every gate: formatting, vet, lint, tidiness, the
  Go tests, the Markdown lint and shellcheck.
- `make test-public-gate` checks which sign-offs the publication gate
  accepts; it needs gitleaks from `mise.toml`, and is part of
  `make check`.
- `make test-refuse-published` checks that a published release refuses
  a re-run of the release workflow; it needs yq from `mise.toml`, and is
  part of `make check`.
- `make test-image-gate` builds the push gate's image and checks it.
  Docker is needed.
- `make test-chart` renders the chart and checks it; it needs helm,
  kubeconform and yq from `mise.toml`, and is part of `make check`.
- `make test-chart-cluster` checks the chart on a kind cluster. Docker
  and kind are needed.
- `make test-image-proxy` builds the egress proxy and checks its
  decisions. Docker and the internet are needed.

## Tests

- Assert the state that must be present, never only the absence of an
  error.
- See every new test fail once before trusting it.

## Source headers

Source files, workflows and the Makefile start with:

    Copyright The releve Authors
    SPDX-License-Identifier: Apache-2.0

## Decisions

A decision that binds more than one component or a public interface, is
costly to reverse, or departs from an upstream default gets an ADR in
`docs/adr/`, with a line in its index. A record is for a decision a
reader would otherwise undo without knowing what breaks; what a version
includes, and what waits for a later one, belongs in the GitHub issues
and their milestones, which `docs/roadmap.md` lists.
