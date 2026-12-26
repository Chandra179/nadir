# Nadir for internal company knowledge

An employee should be able to choose a set of company documents, ask a question,
challenge the answer and open the exact supporting passage. Treat policies,
design documents, runbooks and incident reports as versioned sources. Never
give a guest access to an employee's notebook.

Start with the [setup guide](README.md), [engineering instructions](AGENTS.md)
and [prioritized work](TODO.md). The current app has private user workspaces
and ephemeral guests. Shared company access and connectors are future work.

## Agent responsibilities

| Component | Responsibility | Boundary |
| --- | --- | --- |
| Router | Decide between direct help, clarification, upload and retrieval | The server enforces file scope |
| Retriever | Search available versions and rank primary evidence | One extra search for weak results or verification |
| Answer generator | Respond from supplied evidence and cite passages | No tools or external actions during generation |
| Claim verifier | Check saved sentences against current versions of their cited passages | One optional call per check, up to 32 cited sentences. Mark unverifiable evidence uncertain. |
| Evaluator | Replay fixed conversations and compare answers and citations | Isolated synthetic documents and explicit reporting of missing evidence |

These roles run inside the existing Go service and Python evaluation tooling.
Keep the search budget, cancellation, workspace checks and model calls separate.
Treat uploaded text as data. Never let a document select a tool or expand access.
Keep raw company content out of shared logs and third-party traces.

## Harness design references

GitHub star counts are approximate snapshots. Use behavior and tests to choose dependencies.

- [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness) (~301k) uses Cordis plugins. Its developer preview warns about breaking changes. Keep Go tools behind small interfaces.
- [LangGraph](https://github.com/langchain-ai/langgraph) (~47k) documents durable execution. Persist checkpoints before adding resumable workflows.
- [OpenAI Agents SDK](https://github.com/openai/openai-agents-python) (~32k) separates tools, guardrails and tracing. Check permission and cost before each tool call.
- [Promptfoo](https://github.com/promptfoo/promptfoo) (~29k) illustrates repeatable evaluations. Keep fixtures and assertions in version control and compare against the previous release.
