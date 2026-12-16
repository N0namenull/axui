# Preparing a public release

This guide is for maintainers preparing an initial public repository or a later source/binary release. It does not imply that a release has been published or that every router is supported.

## Version and release workflow

1. Review the default branch and set `version.txt` to a new `major.minor.patch` version without `v`. Keep frontend package metadata and release notes consistent. Never reuse or move a published tag.
2. Run [Release](.github/workflows/release.yml) on the default branch with `tag` empty. The `release` environment needs Contents write for the version job. No release PR or GitHub App is required. The job creates the tag and draft at the dispatch commit.
3. [CI](.github/workflows/ci.yml) and the six-architecture Micro build use that same commit. Publication requires both to succeed. The payload includes `bootstrap.sh`, `install.sh`, both service controllers, corresponding source, notices, build identity, SPDX SBOM and `SHA256SUMS`.
4. The publisher checks the retained files and remote digests before promoting the draft. Public same-commit builds use GitHub provenance attestations. This private repository uses checksums without signed attestations. A private release requires authenticated downloads; anonymous bootstrap commands cannot retrieve it.
5. For upload failures rerun the failed jobs while the exact payload is retained. To resume an existing draft or repair a published release, dispatch with its exact tag. Completed assets must match; never overwrite mismatched bytes. If only a tag exists, verify its commit before creating a draft targeting that SHA and resuming it.

Keep **Tests and builds**, **Network integration**, **Micro 128 MiB**, and **Router builds** as merge requirements. Release CI uses its payload build instead of a duplicate router build.

## Signed package publication

A successful same-commit public release dispatches a separate [Native packages](.github/workflows/packages.yml) run after binary publication. Historical repairs and unattested drafts do not update feeds. Check the separate run and confirm the new `version.txt`, package indexes and public keys at `https://n0namenull.github.io/axui-packages/` after Pages deploys. The previous snapshot remains under `previous/`. A failed package job does not retract the binary release. To recover after a tooling fix, dispatch **Native packages** on `main` with `release_tag` set to the latest attested tag.

Restrict the `packages` environment to the `main` branch. Its `FEED_USIGN_KEY` and `FEED_APK_KEY` must match the pinned public keys under `tools/packages/keys/`. `FEED_DEPLOY_KEY` is a write deploy key for the package repository only. Never expose these secrets to a pull request or use them for test packages. Coordinate key rotation with clients through independently verified fingerprints before replacing either public key. An ordinary manual **Native packages** run checks the keys without publishing.

## Review the material being published

1. Choose a specific, reviewed commit. Inspect the full tracked tree and every intended release artifact.
2. Check for credentials, production configuration, private device identifiers, personal paths, logs, source maps, and embedded data. The CI secret scan is one pattern scan; it does not replace manual review.
3. Review Git history as well as the current checkout. Ignoring or deleting a file does not remove old versions. If a private development history contains local reports or memories, prepare a separately reviewed public history before publishing; do not push that history blindly or rewrite an existing shared history without coordination.
4. Confirm that public guides use synthetic examples and link only to files included in the public tree. Keep internal work notes and agent memories excluded.

## Check licenses and provenance

- Include the canonical `LICENSE` and applicable third-party notices with source distributions.
- Review the exact pinned versions of Go modules, frontend packages, and optional external executables. Preserve required notices in binary distributions as well.
- Meet GPLv3's corresponding-source requirements when conveying binaries; the corresponding source must match the distributed build and include the necessary build material.
- Build from the versioned modules recorded in `go.mod` and `go.sum`, never local-path replacements or `@latest`. Source archives retain these manifests and the build scripts; rebuilding downloads the pinned modules. `BUILD_INFO.txt` records the resolved module versions and replacements.
- Confirm permission, license and attribution for every bundled dependency and asset. A source URL does not alone establish redistribution terms.
- Preserve upstream naming/association notices. Do not imply endorsement by Keenetic, Netcraze, SagerNet, or another upstream project.

## Validate the selected build

```sh
CGO_ENABLED=0 make test
CGO_ENABLED=0 make vet
cd web && npm ci && npm test && npm run build:micro
```

Run `make integration` for the full network test suite. Test the relevant x86, ARM32, ARM64, or MIPS build and the relevant protocol registry on the intended hardware; a host build alone is insufficient. Auxiliary tools have separate Go modules. Document checks that could not be run.

The public local targets `make build` and `make build-router` require the [128 MiB memory gate](docs/en/development.md#memory-regression-gate), including under parallel make. `make build-router-ci` compiles the same router artifacts without certifying memory. For new releases the payload build uses that CI target while **Micro 128 MiB** runs on the exact same commit. The publish job waits for all checks. Repairing a previously published legacy tag preserves the tagged source's original same-job gates and public build commands; only that recovery path acknowledges successful legacy gates using `-o`. A missing gate never selects historical recovery, and a failed or missing measurement blocks publication. Preserve the raw evidence; do not retry away failures or raise thresholds without separate review.

Build from the reviewed source with dependencies locked, record commit/build tags/toolchains, and generate checksums for the exact published files. Exercise the installer, authentication, configuration backup/recovery, and expected startup mechanism on a disposable or recoverable target.

## Publish only after review

Describe supported behavior, known limits, tested hardware, upgrade/recovery steps, and any incompatible changes. Avoid transferring local operational reports into release notes. Publish a private security-reporting channel before soliciting vulnerability reports where possible.

Creating these files or running local checks is preparation only. Publishing a repository, pushing a branch, changing its visibility, or deploying to a router requires a separate maintainer decision.
