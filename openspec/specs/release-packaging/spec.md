# release-packaging Specification

## Purpose
The release assets both registries read, and the platforms they cover.

## Requirements

### Requirement: Registry release assets
Pushing a `v*` tag SHALL build a GitHub release with one zip per platform named `terraform-provider-rso_<version>_<os>_<arch>.zip`, a `terraform-provider-rso_<version>_SHA256SUMS` file, its detached GPG signature `..._SHA256SUMS.sig` and `terraform-provider-rso_<version>_manifest.json` declaring plugin protocol 6.0. The same release SHALL serve the Terraform Registry and the OpenTofu Registry.

#### Scenario: Tagged release
- **WHEN** a maintainer pushes `v0.1.0`
- **THEN** the release workflow imports the key from `GPG_PRIVATE_KEY` and `PASSPHRASE`, signs the checksums and publishes the assets

#### Scenario: Release config check
- **WHEN** CI runs on a pull request
- **THEN** `goreleaser check` passes and a single-platform snapshot builds without signing

### Requirement: Platforms
Releases SHALL include linux, windows, darwin and freebsd on amd64 and arm64, linux, windows and freebsd on 386, and linux and freebsd on arm.

#### Scenario: Apple silicon
- **WHEN** `terraform init` runs on darwin/arm64
- **THEN** a matching zip exists in the release
