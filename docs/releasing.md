# Releasing

How a release is cut, and how to finish or abandon one whose workflow
failed part way. How the release workflow works is described in
[architecture.md](architecture.md#releases); the decisions are in
[ADR 0007](adr/0007-signed-releases.md) and, for the image that is not
published, [ADR 0008](adr/0008-claude-code-image-not-published.md).

## Cutting a release

1. Wait for every workflow to pass on the push to `main` of the exact
   commit to release, not only the one that looks relevant. CI, CodeQL,
   Docs, the publication gate and Scorecard each report separately:

   ```sh
   gh api repos/aimd54/releve/commits/<sha>/check-runs \
     --jq '.check_runs[] | "\(.conclusion)\t\(.name)"'
   ```

   A skipped job is an answer; a pending one is not. A job re-run after
   a failure is listed once per attempt, and its latest attempt is the
   one that counts. The release workflow itself checks only `ci.yml`,
   so it is not a substitute for reading the list.
2. Tag that commit by name, so the tag cannot land on whatever `HEAD`
   has since become, and push the tag:

   ```sh
   TZ=UTC git tag -a v0.1.0 -m "releve v0.1.0" <sha>
   git push origin v0.1.0
   ```

   The tag is annotated and its message is the project and the version,
   nothing else. `TZ=UTC` sets the tagger date's offset, which the
   publication gate requires to be `+0000`. Read the date before pushing
   the tag:

   ```sh
   git for-each-ref --format='%(taggerdate:iso)' refs/tags/v0.1.0
   ```

3. Watch the run of `release.yml` for the tag until the release is
   published.
4. If the release needs notes beyond the changelog goreleaser generates,
   add them once the release is published. `--notes-file` replaces the
   whole text, so put the new notes above the published changelog:

   ```sh
   gh release view v0.1.0 --json body --jq .body > changelog.md
   cat notes.md changelog.md > release-notes.md
   gh release edit v0.1.0 --notes-file release-notes.md
   ```

5. After the first release only: the GHCR packages `releve-gate`,
   `releve-proxy`, `releve-session-opencode` and `charts/releve` are
   created private. Make each one public in its package settings.

A pushed tag is final. Deleting, moving or force-updating anything under
`refs/tags/v*` is refused by the repository's `protect-release-tags`
ruleset. The signatures name the tag in their identity, and a reader
finds a release by it; a tag that can be repointed makes verifying it
meaningless.

## What each job leaves behind

The first two jobs run side by side, the others in order, and each starts
only if the ones before it passed. `images`, `chart` and `binaries` also
begin with the check that `unpublished` makes, because re-running one of
them alone does not run `unpublished` again. A failure leaves everything
the earlier jobs pushed in place.

| Job | Pushes | Left behind when a later step fails |
|---|---|---|
| `ci-passed` | nothing | nothing |
| `unpublished` | nothing; it refuses a tag whose release is published | nothing |
| `images` | each image tagged with the version to `ghcr.io/aimd54`, then a signature and an SBOM attestation on its digest | image tags that point at signed digests; with `fail-fast`, the other matrix legs are cancelled, so some images may be pushed and others not |
| `chart` | the chart at the release version to `ghcr.io/aimd54/charts`, then a signature on its digest | a chart version whose defaults name the images of this run |
| `binaries` | goreleaser creates a draft GitHub release and uploads the archives, SBOMs, `checksums.txt` and its signature; then `images.yaml`, its signature and `chart` are uploaded and the draft is published | a draft release for the tag, holding some or all of its assets |

The GitHub release stays a draft until the last step publishes it. The
images and the chart are in the registry as soon as their job pushes
them, and once the packages are public anyone can pull them. Their tags
are mutable: until the release is published, a later run of the same tag
moves them to the digests it builds, and the earlier digests stay in the
registry, signed but untagged.

Once the release is published, a run for its tag is refused before it
pushes anything, by `ci/scripts/refuse-published`. The script asks the
GitHub API for the release by tag. That endpoint does not return drafts,
so a tag with only a draft passes like a tag with no release, and
read-only access to the contents is enough. Any other answer, or none,
fails the run. A run uses the workflow files of the tagged commit, so
this holds only for tags whose commit contains the script: do not re-run
the release workflow for v0.2.2 or an earlier tag, since such a run moves
the registry tags before it fails.

## Finishing a failed release

Look at the release first. If it is published, a re-run is refused: when
it lists all its assets, the release is complete and the failed run needs
nothing more; when it does not, release the next patch version.

A re-run uses the same commit and the workflow files of the tagged
commit, so it can only recover from a failure outside the repository: a
registry or API error, a runner lost, a timeout. A defect in the
workflow, the scripts or the code needs a new commit, and so a new
version; see the next section.

1. Leave any draft release the run left for the tag in place. With
   `replace_existing_draft` set in `.goreleaser.yaml`, goreleaser lists
   the repository's releases, deletes the draft whose name is the tag,
   and creates a new draft, so the re-run's assets do not collide with
   the earlier ones. The re-run reads `.goreleaser.yaml` from the
   tagged commit: for a tag on a commit without that setting, delete
   the draft by hand. goreleaser also deletes only the first such draft
   it finds, and `gh release upload` attaches to whichever draft for
   the tag GitHub returns, so delete any extra drafts for the tag by
   hand too:

   ```sh
   gh release list --limit 10   # a draft shows as "Draft"
   gh release delete v0.1.0 --yes
   ```

   `make test-release` checks this against a fake GitHub API that,
   like GitHub, finds only published releases by tag and lists drafts
   with the rest. The first real re-run over a draft is still to be
   seen; if it ends with two drafts for the tag, or goreleaser fails on
   the existing one, delete the drafts as above and re-run again.
2. Re-run all jobs of the run, from its page or with
   `gh run rerun <run-id>`. Re-running only the failed jobs would need
   the artifacts uploaded by the earlier attempt (`ref-*`,
   `release-out`), and whether a re-run attempt can download them is not
   documented by GitHub.
3. Check the result as for any release: the release is published, lists
   `images.yaml` and `chart`, and the signatures verify with the commands
   in [install.md](install.md).

A run can be re-run up to 30 days after it started. Past that, abandon
the version.

## Abandoning a version

When the fix needs a new commit, or the run is too old to re-run:

1. Delete the draft release, if there is one, with
   `gh release delete v0.1.0 --yes`. The tag stays, without a release.
2. Release the fixed commit under the next patch version. The abandoned
   number keeps its tag, which cannot be moved.
3. The images and chart of the abandoned version stay in GHCR. Delete
   them from each package's settings, or leave them: no published
   release refers to them.
