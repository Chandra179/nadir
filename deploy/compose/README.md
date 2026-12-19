# Compose

The base Compose file runs one Go API container. Durable data lives in hosted Qdrant, and
inference runs through the configured cloud endpoints. The development dashboard runs
separately.

From the repository root, copy `.env.example` to `.env` and fill in the hosted
credentials. Set `QDRANT_URL=https://<cluster-endpoint>` and
`QDRANT_API_KEY` using the cluster’s Database API key. Nadir uses TLS gRPC
on port 6334 unless you specify a gRPC port in the URL. Fill in the Groq and
Cloudflare credentials in the same file. Compose reads `.env` for
interpolation when run from the repository root. Then run:

```sh
podman compose -f "$PWD/deploy/compose/compose.yaml" up -d --build
curl -fsS http://127.0.0.1:8100/api/v1/ready
```

The host port is published on loopback. For hosted Google sign-in, see [Private workspaces](../../README.md#private-workspaces-for-a-hosted-go-api).
The source mount overlay applies to single-user operation.

The API checks Qdrant and model catalogs without running inference. Send an
actual query to verify inference capacity. Enable optional hosted reranking,
enrichment, or PDF intake with `RERANKER_ENABLED=true`,
`CONTEXTUAL_ENABLED=true`, or `PDF_ENABLED=true`, respectively. PDF intake
also requires `LLAMA_CLOUD_API_KEY`. If you change a role’s `*_API_KEY_ENV`
name, pass the corresponding secret into the `app` container in a Compose
override.

To mount an existing source directory, set an absolute `DOCUMENTS_DIR` and
add the sources overlay. The overlay passes the mounted directory to Nadir as
`/app/source`. Trigger ingestion after the API becomes ready:

```sh
podman compose -f "$PWD/deploy/compose/compose.yaml" -f "$PWD/deploy/compose/compose.sources.yaml" up -d --build
curl -fsS -X POST http://127.0.0.1:8100/api/v1/documents
```

Keep a remotely deployed API on a private network or behind access controls.
Run one replica while stream replay, cancellation, and write coordination
use in-process state.

Use distinct `QDRANT_COLLECTION`, `SEMANTIC_CACHE_COLLECTION`, and
`HISTORY_COLLECTION` names for a staging stack. Consult the
[cutover steps](../../README.md#reindex-and-cut-over) before moving an
existing index to the hosted embedding model.

## Debian 13 production deployment

The production overlay adds a non-root static file
server for the React dashboard. The shared host proxy routes /api/* to
127.0.0.1:8100 and everything else to 127.0.0.1:3100. Keep NADIR_PORT at
8100 and leave HOST_DOCUMENTS_PATHS unset. Run one API replica. Use the
[shared infrastructure setup](https://github.com/Chandra179/infra) for
rootless Podman, lingering and the host Caddy configuration.

On a shared VPS with existing project `.env` files, run
`~/work/infra/scripts/migrate-secrets` after updating all three checkouts
and before creating external files or restarting services.

Use the deployment account from ~/work/nadir. Create the private
environment file once and fill in the credentials described above.

```sh
cd ~/work/nadir
install -d -m 700 "$HOME/.config/secrets"
test -e "$HOME/.config/secrets/nadir.env" || install -m 600 .env.example "$HOME/.config/secrets/nadir.env"
nano "$HOME/.config/secrets/nadir.env"
```

Before the first deploy or upgrade, configure [Google sign-in](../../README.md#private-workspaces-for-a-hosted-go-api).
Set `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URI`,
`SESSION_SECRET`, `AI_DAILY_BUDGET_MICRO_USD` and `AI_MAX_REQUEST_MICRO_USD`.
The production launcher defaults `PDF_ENABLED` to `true` when
`LLAMA_CLOUD_API_KEY` is present in `~/.config/secrets/nadir.env`.
Uploaded PDFs then go to LlamaParse for conversion. Set `PDF_ENABLED=false`
to disable this explicitly. Without the key, leave PDF intake disabled.

Review the [budget calculation](../../README.md#production-ai-budgets).
After deployment check that a signed-out request to `/api/v1/sessions` returns
401 and sign in from the public HTTPS dashboard. Readiness alone skips login.
The production wrapper uses the system Python, PyYAML and python-dotenv
installed by Debian's podman-compose package. It supplies missing optional
keys as empty strings so Podman Compose 1.3 applies the expected defaults.
Run `/usr/bin/python3 deploy/compose/test-production.py` from the repository
root to verify missing credentials and limits with synthetic settings.
The overlay always enables production mode. The base Compose file alone is
for development.

Preserve the named `nadir_usage` volume across updates and restarts. It stores
the current UTC day, reserved amount and pseudonymous account counters. Removing
it resets daily limits. Use one API process and one persistent volume. Verify
after rollout that a signed-in test account can use a private workspace, that
another cannot see its data and that usage survives an API restart. Local
health checks deliberately skip identity verification.

GitHub Actions tests the repository, builds both images, and publishes
commit tags to GHCR on main. As the deployment user, log in once using
`podman login --authfile ~/.config/containers/auth.json ghcr.io` with package
read access. The installer verifies both revisions before restarting the
service with `--no-build`. It checks the dashboard, API liveness, dependency
readiness and signed-out sessions. If activation fails it restores the
previous pair when both running containers were available.

The Go API has a one-core quota, 768 MiB cap and 576 MiB Go memory target.
The dashboard has a quarter core and 128 MiB. Both use one Go scheduler
thread for Go execution and retry up to five failed exits. The local
development stack still supports source builds.

```sh
deploy/compose/install-service
```

The unit uses the local images at boot. Podman restarts exited containers.
Check readiness after startup. A running unit alone does not guarantee the
hosted dependencies are reachable.

```sh
deploy/compose/production ps
curl -fsS http://127.0.0.1:3100/
curl -fsS http://127.0.0.1:8100/api/v1/ready
journalctl --user -u nadir.service -n 30
```

For manual updates, pull with `git pull --ff-only` and rerun `deploy/compose/install-service`.
Run `systemctl --user restart nadir.service` after changes to `~/.config/secrets/nadir.env`. This interrupts
active chats. To stop the stack and disable startup, run
`systemctl --user disable --now nadir.service`. Keep the credentials private and avoid
sharing Compose config output, which contains interpolated credentials.

### Automatic VPS updates

After the first working deployment, run this once as the same rootless
deployment user. Use a clean checkout on main, persistent GHCR login as above,
noninteractive Git read access and a lingering systemd user manager.
Only enable this for a trusted repository. Protect main and restrict GHCR
write access because published revisions can run code as the deployment user.

```sh
cd ~/work/nadir
git pull --ff-only
deploy/compose/enable-updates
```

The timer checks the current main tip every two minutes. It waits for both
commit-tagged images and checks their revision labels before fast-forwarding
and running the installer. A missing image while CI is running will be retried.
If main advances again, intermediate commits can be skipped. A failed build
leaves the running version in place. Updates interrupt active chats.

The installer checks readiness and attempts to restore the previous image
pair on activation failure when both old containers were available. This
does not revert the checkout, configuration or data. After an installer
failure, the timer skips that revision to avoid repeated outages. After
fixing the cause, retry with `deploy/compose/install-service` or push a new
revision. Re-run `enable-updates` after changes to the timer or updater unit.

```sh
systemctl --user list-timers nadir-update.timer
journalctl --user -u nadir-update.service -n 50
# Pause future checks before manual maintenance. Let any active update finish.
systemctl --user disable --now nadir-update.timer
```
