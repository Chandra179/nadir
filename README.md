# Nadir
See [START.md](START.md) for the enterprise notebook direction and [TODO.md](TODO.md) for release criteria.

Search your documents by keyword and meaning. Ask questions in the dashboard
and follow citations back to the source passages.

## Run it (Linux or macOS)

Install the [Go version specified in go.mod](go.mod), Node.js 24, Make, Bash, curl and Python 3.

1. Run `cp .env.example .env` once.
2. Fill in the five required settings in `.env`.

   | Service | Settings |
   | --- | --- |
   | Qdrant | `QDRANT_URL` (HTTPS cluster URL), `QDRANT_API_KEY` (Database API key) |
   | Groq | `GROQ_API_KEY` |
   | Cloudflare Workers AI | `CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_API_TOKEN` (read and write access) |

3. Start the API and dashboard in separate terminals from the repository root.

   ```sh
   # Terminal 1
   make run

   # Terminal 2
   cd web/dashboard && npm ci && npm run dev
   ```

4. Open [localhost:3002](http://localhost:3002), upload [cache.md](eval/samples/cache.md)
   and ask “How does Redis process commands?”

The API runs on [localhost:8100](http://localhost:8100/api/v1/ready).
Local mode has no login. Keep it on loopback.

**Data privacy** — Qdrant stores indexed documents and chat history. Cloudflare
and Groq process queries and document text. Optional PDF support sends the
original file (up to 90 MB) to LlamaParse. Enable it with `PDF_ENABLED=true` and `LLAMA_CLOUD_API_KEY`.

## Development

Run `make check` for Go tests, vet and build. Run `npm test` in `web/dashboard`
for dashboard tests.

[Configuration](internal/bootstrap/configuration/config.yaml) ·
[Deployment](deploy/compose/README.md) · [Evaluation](eval/README.md) ·
[Documentation](docs/README.md)
