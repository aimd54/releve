# Security

Report a vulnerability privately through GitHub's private vulnerability
reporting on this repository ("Security" > "Report a vulnerability").
Please do not open a public issue.

There is no release yet, so only the default branch is supported.

## Verifying a release

Images, the chart and the binaries' `checksums.txt` are signed
keylessly by the release workflow, and each image has an SPDX SBOM
attested to its digest. The README's Install section gives the cosign
commands that check a digest against the workflow's identity.
