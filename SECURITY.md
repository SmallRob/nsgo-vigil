# Security policy

## Supported versions

Only the latest released version receives security fixes until further notice.

## Reporting a vulnerability

Please do **not** file a public issue for security problems. Report them privately through GitHub's **Security → Report a vulnerability** advisory form for this repository, or contact the maintainers listed for the `nsgo-dev` organization.

Include:

- affected version and platform,
- steps to reproduce or a proof of concept,
- impact and any suggested fix.

You should receive an acknowledgement within a few days. Once the issue is validated and fixed, a new release is published and the advisory is disclosed with credit unless you ask otherwise.

## Security model

- **No default password.** The web lock is disabled until an administrator password is configured (`Settings` or `VIGIL_ADMIN_PASSWORD`). A locked server returns `423` for protected API calls and requires the password again after restart if the lock state was persisted.
- **No credentials in responses.** `GET /api/settings` returns `admin_password_set` instead of the password; `remote.env` credentials stay server-side and are never serialized to the API.
- **Read-only remote probes.** SSH collection runs only the fixed read-only POSIX probe.
- **Local data.** Settings, samples, snapshots and logs live under `$VIGIL_HOME`; the desktop stores preferences in the user profile directory.
- **Network exposure.** The server listens on `127.0.0.1` by default. Binding to `0.0.0.0` exposes the dashboard to the network; configure an administrator password and place the service behind a trusted network or reverse proxy with TLS.
