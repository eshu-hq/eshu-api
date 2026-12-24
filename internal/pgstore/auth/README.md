# internal/pgstore/auth

PostgreSQL auth and identity storage (`package authstore`), ported from `eshu/go/internal/storage/postgres` under `eshu-hq/eshu-api#890` Wave 2.

Covers browser sessions, scoped API tokens, local identity auth/MFA/TOTP, bootstrap credentials and setup seal, admin identity reads/mutations, external provisioning, OIDC/GitHub/SAML login and provider configs, and sign-in policy.

See `doc.go` for package overview.
