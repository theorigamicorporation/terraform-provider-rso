# Prepare the provider for the public registries

## Why

The provider is meant to be published on the Terraform Registry and the
OpenTofu Registry, the same way as `theorigamicorporation/edgeos`. Before this
change lint failed, CI could not fetch the private SDK, three importable
resources had no import docs, the README did not follow the layout of the
other providers, and there were no specifications.

## What changes

- Fix the golangci-lint findings.
- CI and the release workflow fetch the private SDK with `GO_PRIVATE_TOKEN`
  or the organisation's `GH_TOKEN`; the release reads the GPG passphrase from
  `PASSPHRASE`, like the edgeos provider.
- tfplugindocs 0.25.0, so every import section shows an `import` block next
  to `terraform import`; import examples for all 18 importable resources and
  import steps in the acceptance tests of `rso_app` and `rso_postgres_cluster`.
- README in the registry layout with the RSO lockup, badges for both
  registries, compatibility, limitations, FAQ and support; CONTRIBUTING,
  SECURITY and the code of conduct point at RSO contacts.
- OpenSpec specs for the provider core, the tooling, release packaging and
  the documentation.

## Non-goals

- Making the repository public, tagging a release, creating the GPG key or
  submitting to either registry. The owner does those by hand.
- Reading more attributes back from the platform for `rso_app` and
  `rso_postgres_cluster`. The limitation is documented instead.
