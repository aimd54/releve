# Maintainers

- aimd54 (<https://github.com/aimd54>)

## Cutting a release

Wait for every workflow to pass on the commit, tag it by name with an
annotated tag whose message is `releve vX.Y.Z`, and push the tag: the
release workflow publishes from there. A pushed tag is final. The steps,
and how to finish or abandon a release whose workflow failed part way,
are in [docs/releasing.md](docs/releasing.md).
