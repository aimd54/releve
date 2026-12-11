# ADR-0007: Releases are signed by the tag workflow, and the gate mints GitHub App tokens

- Status: accepted
- Date: 2026-12-11
- Deciders: aimd54

## Context

A session runs an image that holds the agent, and the push gate beside
it holds the forge credential. A deployment that names an image by tag
runs whatever the tag points to when the pod pulls it, so a moved tag
or a pushed image changes what holds the credential without any change
to the deployment.

The gate's credential is, on GitHub, a personal access token: long
lived, and valid for every repository the account can reach.

## Decision

Every image and the chart are released from the tag workflow only, and
signed keylessly with that workflow's identity. Each image carries an
SPDX SBOM attested to its digest. The chart's default values name the
images by digest, and `checksums.txt` of the command-line binaries is
signed the same way. A tag releases a commit only if it is reachable
from `main` and the latest CI run on push for that commit concluded
successfully. The release is created as a draft and published once the
image digests and the chart's reference are attached.

Where the forge is GitHub, the gate holds a GitHub App's private key
instead of a token. It mints an installation token per session, limited
to the session's three repositories, and renews it ten minutes before
it expires.

## Alternatives

A signing key in a repository secret: a key to rotate and to leak,
where the workflow's identity needs neither.

buildx's own SBOM and provenance attestations: they turn the image's
digest into an index, and cosign verifies the attestations it made
itself.

The gate holding a personal access token on GitHub as well: it is long
lived and reaches every repository the account can.

## Consequences

Verification needs cosign and the identity regular expression given in
the README.

Images are linux/amd64 only.

The GitHub App mode requires the session, state and memory repositories
to share one owner, and the app to be installed on that owner. The gate
refuses a session repository whose owner differs from the state and
memory owner; it does not check that the installation's account matches
that owner, so a mismatch shows up as the forge refusing the token.

The token's reach does not replace the gate's rules, which still bound
every push.

A CI run started again by hand through `workflow_dispatch` does not
satisfy the release check, which accepts runs triggered by push only.
