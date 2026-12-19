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

The host port is published on loopback. For a hosted Go deployment behind
Cloudflare Access, see [Private workspaces](../../README.md#private-workspaces-for-a-hosted-go-api).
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

The production overlay adds a Node 24 build and a non-root static file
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

Build the two images sequentially to limit peak memory, then register
the user service. Use the same account for builds and systemd.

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

For updates, pull with `git pull --ff-only` and rerun `deploy/compose/install-service`.
Run `systemctl --user restart nadir.service` after changes to `~/.config/secrets/nadir.env`. This interrupts
active chats. To stop the stack and disable startup, run
`systemctl --user disable --now nadir.service`. Keep the credentials private and avoid
sharing Compose config output, which contains interpolated credentials.
