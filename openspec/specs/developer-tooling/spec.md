# developer-tooling Specification

## Purpose
How the provider is built, linted, tested and checked, locally and in CI.

## Requirements

### Requirement: Pinned toolchain
The repository SHALL pin Go, golangci-lint, Terraform, OpenTofu, just and goreleaser in `.tool-versions`, and CI SHALL install the same versions from that file.

#### Scenario: Version bump
- **WHEN** a version in `.tool-versions` changes
- **THEN** CI uses the new version without other edits

### Requirement: justfile entry point
A `justfile` SHALL provide build, install, fmt, lint, test, testacc (Terraform and OpenTofu), testacc-real, cover, docs, docs-check, release-check, fake-server and clean recipes, and CI SHALL call these recipes.

#### Scenario: Real platform guard
- **WHEN** `just testacc-real` runs without `RSO_ACC_LIVE=1` and `RSO_TENANT`
- **THEN** it refuses to run and explains that the tests create real resources

### Requirement: Fake API
An in-memory fake RSO API (`internal/fakerso`) SHALL implement the operations the provider uses, and the acceptance tests SHALL apply the configurations under `examples/` against it.

#### Scenario: Trying the examples
- **WHEN** a developer runs `just fake-server`
- **THEN** it prints the `RSO_*` variables that point terraform or tofu at it

### Requirement: Quality gates
CI SHALL run lint, `go mod tidy` cleanliness, unit tests with the race detector, acceptance tests on a matrix of Terraform and OpenTofu versions, a docs drift check, a goreleaser config check and a coverage gate over `internal/...`. CodeQL and OpenSSF Scorecard SHALL run once the repository is public.

#### Scenario: Docs drift
- **WHEN** a schema or example changes without regenerated docs
- **THEN** the docs job fails and says to run `just docs`

### Requirement: Runners
While the repository is private, CI SHALL run on the self-hosted runner named in the `PRIVATE_RUNNER` variable, and once it is public SHALL only use GitHub-hosted runners.

#### Scenario: Public repository
- **WHEN** the repository is public
- **THEN** every job runs on `ubuntu-latest`
