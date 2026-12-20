# 0006 — Chat streaming and history

Conversation owns generation. On the default document path, return sources and a stream URL before starting the model. Startup failures arrive as stream errors so users can inspect evidence without waiting for inference.

Keep a bounded event log per turn. SSE subscribers resume with `Last-Event-ID` within the retained window. Disconnecting leaves generation running. Explicit cancellation stops it and saves the partial answer.

Editing replaces the selected turn and removes later turns because they depend on the old question. Conversation coordinates cancellation and revision checks so stale work cannot restore removed history.
