# Compose

## Local development

Copy [.env.example](../../.env.example) to `.env` once and fill in the
[hosted credentials](../../README.md). From the repository root, run

```sh
podman compose -f "$PWD/deploy/compose/compose.yaml" up -d --build
curl -fsS http://127.0.0.1:8100/api/v1/ready
```

The base stack runs one API on loopback. Start the [dashboard](../../README.md)
separately and upload documents. Readiness checks dependencies. Send a query
to test inference. Optional settings include `RERANKER_ENABLED=true`,
`CONTEXTUAL_ENABLED=true` and `PDF_ENABLED=true` with `LLAMA_CLOUD_API_KEY`.

Give staging its own `QDRANT_COLLECTION`, `SEMANTIC_CACHE_COLLECTION` and
`HISTORY_COLLECTION`. When changing embedding models, dimensions or prefixes,
reindex from originals and [verify retrieval](../../eval/README.md) before
switching collections.

## Debian 13 production deployment

Use the [shared infrastructure setup](https://github.com/Chandra179/infra)
for rootless Podman, lingering and Caddy. Install Debian's `podman-compose`
with its Python dependencies. Keep one API replica because stream replay,
cancellation and indexing coordination use process memory.

Serve the dashboard and API on one HTTPS origin. Route `/api/*` to
`127.0.0.1:8100` and other requests to `127.0.0.1:3100`. As the deployment user,
create a private settings file and log in to GHCR with package read access.

```sh
cd ~/work/nadir
install -d -m 700 "$HOME/.config/secrets"
test -e "$HOME/.config/secrets/nadir.env" || install -m 600 .env.example "$HOME/.config/secrets/nadir.env"
nano "$HOME/.config/secrets/nadir.env"
podman login --authfile ~/.config/containers/auth.json ghcr.io
```

- Set the hosted credentials and both [AI budget limits](#production-ai-budgets).
- Register `https://nadir.chan179.com/api/v1/auth/google/callback` for the
  Google OAuth web client. Set `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`
  and `GOOGLE_REDIRECT_URI`. Generate `SESSION_SECRET` with `openssl rand -hex 32`.
- The production launcher enables LlamaParse when `LLAMA_CLOUD_API_KEY`
  is present unless you set `PDF_ENABLED=false`. PDF intake sends original
  files to LlamaParse. Keep secrets and rendered Compose output private.

Use a clean main checkout with both images published for its commit.

```sh
deploy/compose/install-service
deploy/compose/production ps
curl -fsS http://127.0.0.1:3100/
curl -fsS http://127.0.0.1:8100/api/v1/ready
journalctl --user -u nadir.service -n 30
```

The installer verifies image revisions, enables the user service and checks
the dashboard, API and proxy. Verify Google sign-in and workspace isolation
from the public dashboard. Keep the `nadir_usage` volume across restarts.
Deleting it resets daily limits.

### Automatic VPS updates

GitHub Actions publishes tested images on main and deploys over Tailscale and
restricted SSH. Keep noninteractive Git read access and a persistent GHCR login.
If activation fails, the installer tries to restore the previous running image
pair. A proxy check failure leaves the new images running. Rollback covers
images only. Use the checks workflow's `redeploy` option to retry published images.

For manual updates, run `git pull --ff-only` then `deploy/compose/install-service`.
After editing secrets, run `systemctl --user restart nadir.service`. Restarts
interrupt active chats. To stop and disable startup, run
`systemctl --user disable --now nadir.service`.

## Production AI budgets

Set both limits in millionths of a US dollar. Every provider POST, including
retries and failed attempts, reserves `AI_MAX_REQUEST_MICRO_USD` against
`AI_DAILY_BUDGET_MICRO_USD`. A daily limit of 5,000,000 and a per-call maximum
of 20,000 allow 250 calls per UTC day. One upload or turn can use several calls.

Cover the most expensive enabled request, including PDF processing. Recheck
bounds when models or prices change and keep provider spending limits enabled.
`AI_DAILY_CALLS_PER_USER` defaults to 100. Guests share one allowance. Limits
reset at midnight UTC.

## Document chat demo

Guest and signed-in chat share the GPT-OSS window of 131,072 tokens.
Nadir reserves up to 4,096 for generation and fits evidence within the remaining
space after instructions and history. Actual usage depends on retrieved passages.
The defaults retrieve up to twelve results and consider six recent turns.
Use `GENERATOR_CONTEXT_WINDOW_TOKENS`, `GENERATOR_MAX_OUTPUT_TOKENS` and
`CHAT_MAX_CONTEXT_TOKENS` to fit a smaller deployment. Check provider quotas
and the per-call spending reservation before rollout. Verification may issue
a second search.

Qdrant startup needs permission to create integer indexes on `line_start` and
`chunk_index` for existing collections. Existing uploads remain searchable.
Structural enrichment (`STRUCTURAL_ENABLED=true`) applies to new indexing.
To evaluate it on unchanged files, index them in a fresh staging collection.
Guests also get structural cues. Optional LLM enrichment remains disabled for
guests. See the [conversation checks](../../eval/README.md) before enabling
reranking or hosted enrichment.
