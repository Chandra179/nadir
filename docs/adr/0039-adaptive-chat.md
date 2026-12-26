# 0039 — Adaptive chat

Local and signed-in workspaces default to `CHAT_ADAPTIVE=false` until [staging checks](../../TODO.md) pass. Guest workspaces always enable adaptive chat so visitors can ask questions before uploading a file.

Adaptive chat decides whether to search. Adaptive reranking decides whether to reorder search results and remains off by default.

Filters and attachments constrain retrieval. Otherwise the model can answer directly, clarify, request an upload or issue one search. An empty workspace disables search. Inventory errors stay visible. A challenge to the last document answer triggers verification directly. The server may issue one extra search for verification or weak evidence. It can reuse cited passages when fresh results confirm the same document version. Grounded generation uses retrieved evidence with no further tools.

A turn may start with `answer_mode=pending`. Apply the replayable SSE `metadata` event to the same turn to update its mode, sources and citations. Existing sessions need no migration.

See [routing tests and metrics](../../eval/routing.md).
