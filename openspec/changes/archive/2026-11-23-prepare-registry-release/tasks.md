## 1. Build

- [x] 1.1 Fix the golangci-lint findings
- [x] 1.2 Let CI and the release workflow fetch the private SDK with `GH_TOKEN` as a fallback
- [x] 1.3 Read the GPG passphrase from `PASSPHRASE`

## 2. Docs and examples

- [x] 2.1 Upgrade tfplugindocs to 0.25.0
- [x] 2.2 Add `import.sh` for `rso_app`, `rso_docker_registry` and `rso_postgres_cluster`
- [x] 2.3 Add `import-by-string-id.tf` for every importable resource
- [x] 2.4 Add import steps to the `rso_app` and `rso_postgres_cluster` acceptance tests
- [x] 2.5 Document the defaults of `token_url` and `client_id`
- [x] 2.6 Rewrite the README in the edgeos layout with the RSO lockup
- [x] 2.7 Fix the layout table in CONTRIBUTING and add the release steps
- [x] 2.8 Point SECURITY and the code of conduct at RSO contacts

## 3. Verify

- [x] 3.1 `just lint`, `just test`, `just testacc`, `just docs-check`
- [x] 3.2 `just release-check` (goreleaser check and a snapshot build)
