# Contributing

Thanks for helping. A bug report with the provider version, a minimal
configuration and the failing plan or apply output (with secrets replaced) is
the most useful thing you can send.

## Setup

1. Install the pinned toolchain: `asdf install` (see `.tool-versions`). If you
   do not use asdf, install the same versions of Go, golangci-lint, Terraform,
   OpenTofu, just and goreleaser some other way.
2. Run `just` to see the recipes. CI runs the same ones.

## Day to day

```sh
just fmt                 # gofmt and terraform fmt for the examples
just lint                # golangci-lint
just test                # unit tests with -race
just testacc             # acceptance tests with Terraform and OpenTofu
just testacc-terraform -run TestAccQueue   # one test, one CLI
just cover               # coverage over internal/..., fails below the threshold
just docs                # regenerate docs/ after schema or example changes
just docs-check          # fail if docs/ is out of date
just release-check       # goreleaser check and a snapshot build without signing
```

Commit the regenerated `docs/` with your change; CI fails when they drift.

## Layout

| Path | What lives there |
| --- | --- |
| `internal/provider` | The provider, one `resource_<name>.go` per resource with its `resource_<name>_test.go`, data sources in `data_sources.go` |
| `internal/fakerso` | In-memory stand-in for the RSO API, used by the acceptance tests and `just fake-server` |
| `cmd/fake-rso` | Runs the fake API on a local port |
| `examples/` | Runnable configurations; `examples/resources/<name>/` feeds the generated docs |
| `templates/` | Templates for the generated docs |

Sign-in, transport and the typed platform operations live in the Go SDK,
[`rsodev-go`](https://github.com/theorigamicorporation/rsodev-go) (`platform`
package).

## Tests

- Unit tests live next to the code.
- Acceptance tests (`TestAcc*`) start an in-memory fake API per test
  (`internal/fakerso`). The configurations under `examples/` are the test
  configurations, so an example that stops applying fails the build. Each
  resource is expected to cover create, update in place, replacement, import
  and destroy. When you add a resource, teach the fake the operations it
  uses and the checks the platform would make.
- The tests of a provider alias (`TestAccTenantProviderAlias*`) build the
  provider and run the CLI in `TF_ACC_TERRAFORM_PATH` on it, as a user does:
  the in-process provider of the other tests is one server for every
  configuration of the provider.
- Run the acceptance tests with both CLIs before you open a PR
  (`just testacc`).

### Tests against the real platform

`just testacc-real` runs the same tests against the RSO cloud with the
credentials in your environment. **They create real, billable resources** in
the tenant in `RSO_TENANT`, all named `tf-example-*`, and destroy them again.
Use a tenant made for testing. They refuse to start unless `RSO_ACC_LIVE=1`
is set as well:

```sh
RSO_ACC_LIVE=1 RSO_TENANT=... RSO_SERVICE_ACCOUNT_NAME=... \
RSO_SERVICE_ACCOUNT_SECRET=... just testacc-real
```

They never run in CI.

## Trying a local build

```sh
just install
```

prints the `dev_overrides` blocks for `~/.terraformrc` and `~/.tofurc`. With
those in place `terraform plan` and `tofu plan` use your local build. Use
`just fake-server` if you do not want to point it at a real tenant.

## Pull requests

- Keep changes focused and describe what you tested.
- Fill in the pull request template.
- Examples and tests must use example values (`example.com`, documentation
  addresses) and never real keys, tokens or tenant names.
- Add a line to `CHANGELOG.md` under "Unreleased".
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/)
  (`feat:`, `fix:`, `docs:`, `ci:`, `chore:`).

## Releases

A maintainer tags `vX.Y.Z` on `main`. The release workflow builds the zips
for every platform, writes the `SHA256SUMS` file, signs it with the project's
GPG key and attaches the registry manifest. The Terraform Registry and the
OpenTofu Registry both read that GitHub release. Move the "Unreleased" entries
in `CHANGELOG.md` under the new version before tagging.
