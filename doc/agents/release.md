# Knock server release

Run the release helper from a clean checkout of `origin/main` after
testing and pushing the server changes.

| Command | Version |
| --- | --- |
| `./hack/release-knock.sh` | Increment patch |
| `./hack/release-knock.sh patch --dry-run` | Print the next patch version |
| `./hack/release-knock.sh minor` | Increment minor and reset patch |
| `./hack/release-knock.sh major` | Increment major and reset minor and patch |

Patch and minor components run from 0 to 999. After 999, the next
increment advances the next component and resets the lower component
to zero. For example, `v0.1.999` advances to `v0.2.0` and `v0.999.999`
advances to `v1.0.0`.

The helper pushes an annotated `vX.Y.Z` tag with the subject
`Knock Server release vX.Y.Z`. This distinguishes new Knock tags from
inherited upstream FRP tags. Historical `knock-vX.Y.Z` tags remain valid.
When an upstream tag already uses that version, the helper uses
`vX.Y.Z+knock`. The release title remains `vX.Y.Z`.
The workflow publishes Linux AMD64 and ARM64 images through the
`SWR_DOCKER_AUTH` repository secret. It publishes a single `knock-linux.tar.gz` bundle with both binaries,
shared Compose templates, and the deployment script, along with
`SHA256SUMS`. The script finds the latest public image tag directly in SWR.
GitHub marks the `vX.Y.Z` release as Latest.
Schedule and manual workflow runs on a branch build snapshots. To
publish, run the helper or trigger the workflow with a Knock tag.

Verify the published archive and its checksum before deploying.
Follow the [rolling Docker update procedure](../../README.md#rolling-upgrades-with-docker)
and the production authorization rules in [AGENTS.md](../../AGENTS.md).
