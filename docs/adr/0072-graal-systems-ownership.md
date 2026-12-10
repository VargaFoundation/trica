# ADR-0072: trica belongs to GRAAL.SYSTEMS SAS

- **Status**: accepted (2026-12)
- **Concerns**: `go.mod` and every Go import, `pkg/sdk` (the collector contract), `.github/workflows/release.yml`,
  `charts/trica`, `packaging/nfpm.yaml`, `NOTICE`, `LICENSE`, `docs/TRADEMARK.md`, `SECURITY.md`, `CODEOWNERS`,
  [ADR 0016](0016-release-supply-chain.md).

## Context

trica is now owned and published by GRAAL.SYSTEMS SAS. The repository was transferred to
`github.com/graalsystems/trica` on 2026-12-10. Everything that named the previous owner (module path,
registry, signing identity, copyright, marks, contact) had to follow, or the repository would keep
publishing under a namespace its owner no longer controls.

## Decision

- **Owner and marks**: copyright, `NOTICE`, `docs/TRADEMARK.md`, the chart and package metadata name
  GRAAL.SYSTEMS SAS. The security contact is `security@graal.systems`. `CODEOWNERS` names the
  maintainer's account: team handles that do not exist match nothing.
- **Repository**: `github.com/graalsystems/trica`. GitHub redirects the old URL, but nothing in the
  repository relies on that.
- **Go module path**: `github.com/graalsystems/trica`. **This is a breaking change of the collector
  contract.** `pkg/sdk` is public and third-party collectors import it: they must change their import
  to `github.com/graalsystems/trica/pkg/sdk` (and their `go.mod` requirement) to build against 0.1.33
  or later. The Go package API itself is unchanged. A mechanical `sed` on the import path is the whole
  migration. The module proxy keeps serving the old path's versions, so existing builds do not break
  until they upgrade.
- **Registry**: images `ghcr.io/graalsystems/trica` and `ghcr.io/graalsystems/trica-ops`, chart
  `oci://ghcr.io/graalsystems/charts/trica`. The `release` workflow pushes there with the repository's
  own `GITHUB_TOKEN`.
- **Signing identity**: cosign keyless certificates now carry
  `https://github.com/graalsystems/trica/.github/workflows/release.yml@refs/tags/vX.Y.Z`. Verification
  commands in `docs/reference/releasing.md` use that identity; the old identity is not accepted for new
  releases and cannot be, since the workflow no longer runs there.
- **First release**: 0.1.33 is the first published under the new names.
- **Linker flags**: the `-X` version variables in the Makefile, Dockerfile and `release.yml` use the new
  module path (a stale path would build silently with an empty version).

## Not done, on purpose

- Releases and packages up to 0.1.32 are **not** republished or re-signed: copying an artifact under a
  new name would give it a signature identity it never earned. Consumers move to 0.1.33.
- The packages at the previous registry path are not deleted by this change: that is a decision for
  the owner, to be taken once 0.1.33 is published and consumers have moved.
- No alias module at the old path: it would need a repository there, which is precisely what is being
  removed.

## Consequences

- Anyone pinning an image or chart at the old path stays on 0.1.32 until they change the reference.
- Third-party collectors need the one-line import change above; the release notes of 0.1.33 say so.
- Deployments that admit images by cosign identity or registry must allow the new ones before upgrading.
