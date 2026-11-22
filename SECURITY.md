# Security policy

## Supported versions

Security fixes go into the latest minor release.

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private vulnerability reporting
("Report a vulnerability" under the Security tab of this repository) or write
to office@theorigamicorporation.com. You should get an answer within a week.

Include the provider version, the Terraform or OpenTofu version and steps to
reproduce. Leave out real tokens, keys and tenant names.

## Things to know

- The provider signs in with a service account and sends its token over HTTPS.
  Give the service account only the access the configuration needs.
- Secrets end up in the Terraform state: service account tokens, bucket keys,
  queue credentials, webhook signing secrets and the content of `rso_secret`.
  Protect your state.
- Debug logs (`TF_LOG=DEBUG`) contain the requests sent to the API, including
  values, but never the service account secret or the access token.
