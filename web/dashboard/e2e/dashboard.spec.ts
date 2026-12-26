import { test, expect, type Page, type Route } from "@playwright/test";

type SessionState = {
  id: string;
  title: string;
  turn_count: number;
};

const session = (id: string, turnCount: number): SessionState => ({
  id,
  title: "A chat",
  turn_count: turnCount,
});

async function json(route: Route, body: unknown, status = 200) {
  await route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

async function installAPI(page: Page) {
  await page.route("**/api/v1/auth/session", (route) => json(route, { google: false, authenticated: false }));
  let sessions: SessionState[] = [];
  let turnCount = 0;
  let nextTurn = 1;
  let cancelledTurn = "";
  const editRequests: Array<Record<string, unknown>> = [];

  await page.route("**/api/v1/sessions", async (route) => {
    if (route.request().method() === "DELETE") {
      sessions = [];
      await json(route, { deleted: true });
      return;
    }
    await json(route, { enabled: true, sessions });
  });

  await page.route("**/api/v1/sessions/*", async (route) => {
    if (route.request().method() === "DELETE") {
      const id = route.request().url().split("/").pop();
      sessions = sessions.filter((item) => item.id !== id);
      await json(route, { deleted: true });
      return;
    }
    await json(route, { error: "not needed in this deterministic flow" }, 404);
  });

  await page.route("**/api/v1/documents/reset", async (route) => {
    await json(route, { deleted: true });
  });

  await page.route("**/api/v1/documents", async (route) => {
    await json(route, { processed: 1, skipped: 0, failed: 0, names: ["notes.md"] });
  });

  await page.route("**/api/v1/turns/*/cancel", async (route) => {
    cancelledTurn = route.request().url().split("/").at(-2) ?? "";
    await route.fulfill({ status: 204 });
  });

  await page.route("**/api/v1/turns", async (route) => {
    const body = JSON.parse(route.request().postData() ?? "{}") as Record<string, unknown>;
    const id = `turn-${nextTurn++}`;
    const sessionID = typeof body.session_id === "string" && body.session_id ? body.session_id : `session-${id}`;
    if (body.edit) editRequests.push(body);
    turnCount = body.edit ? 1 : turnCount + 1;
    sessions = [session(sessionID, turnCount)];
    await json(route, {
      query: body.query,
      session_id: sessionID,
      top_k: 5,
      generate: true,
      results: [{ file_path: "notes.md", line_start: 4, score: 0.9, text: "Grounded passage." }],
      count: 1,
      elapsed_ms: 10,
      from_cache: false,
      has_answer: false,
      turn_id: id,
      stream_url: `/api/v1/turns/${id}/events`,
      streaming: true,
    });
  });

  await page.route("**/api/v1/turns/*/events", async (route) => {
    const id = route.request().url().split("/").at(-2) ?? "";
    const answer = id === "turn-1" ? "first answer" : id === "turn-2" ? "second answer" : id === "turn-3" ? "edited answer" : "partial answer";
    const terminal = id !== "turn-4";
    const events = [`id: 1\nevent: token\ndata: ${answer}\n`];
    if (terminal) events.push("id: 2\nevent: done\ndata: 1\n");
    await route.fulfill({
      status: 200,
      headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
      body: `${events.join("\n")}\n`,
    });
  });

  return {
    editRequests,
    get cancelledTurn() {
      return cancelledTurn;
    },
  };
}

test.beforeEach(async ({ page }) => {
  page.on("dialog", (dialog) => dialog.accept());
});

test("runs the document, chat, edit-prune, and deletion workflows", async ({ page }) => {
  const api = await installAPI(page);
  await page.goto("/");

  await expect(page.getByText("Ask your documents", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Add files" }).click();
  await page.locator('input[type="file"]').setInputFiles({
    name: "notes.md",
    mimeType: "text/markdown",
    buffer: Buffer.from("grounded test document"),
  });
  await expect(page.getByText("notes.md", { exact: true })).toBeVisible();

  const composer = page.getByPlaceholder("Ask about your documents…");
  await composer.fill("first question");
  await page.getByRole("button", { name: "Send message" }).click();
  await expect(page.getByText("first answer")).toBeVisible();

  await composer.fill("second question");
  await page.getByRole("button", { name: "Send message" }).click();
  await expect(page.getByText("second answer")).toBeVisible();

  await page.getByRole("button", { name: "Edit question" }).first().click();
  const editComposer = page.locator('[data-turn-sequence="0"] textarea');
  await expect(editComposer).toHaveValue("first question");
  await editComposer.fill("edited question");
  await page.locator('[data-turn-sequence="0"]').getByRole("button", { name: "Send", exact: true }).click();
  await expect(page.getByText("edited answer")).toBeVisible();
  await expect(page.getByText("second question")).not.toBeVisible();
  expect(api.editRequests).toHaveLength(1);
  expect(api.editRequests[0]).toMatchObject({ edit: true, edit_sequence: 0, session_id: "session-turn-1" });

  await page.getByRole("button", { name: /^Delete chat / }).first().click();
  await expect(page.getByText("Delete chat?", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(page.getByText("A chat")).not.toBeVisible();

  await page.getByRole("button", { name: "New chat", exact: true }).click();
  await composer.fill("replacement question");
  await page.getByRole("button", { name: "Send message" }).click();
  await expect(page.getByText("partial answer")).toBeVisible();

  await page.getByRole("button", { name: "Stop response" }).click();
  await expect.poll(() => api.cancelledTurn).toBe("turn-4");
  await page.getByRole("button", { name: "Open settings" }).click();
  await page.getByRole("button", { name: "Delete all chats" }).click();
  await page.getByRole("button", { name: "Delete all", exact: true }).click();
  await expect(page.getByText("A chat")).not.toBeVisible();
});

test("keeps PDF errors and replacement inside the mobile composer", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 740 });
  await installAPI(page);
  const name = "e-commerce-order-and-inventory-reservation-system.pdf";
  await page.route("**/api/v1/documents", (route) => json(route, {
    failed: 1, processed: 0, skipped: 0,
    files: [{ name, status: "failed", error: "PDF intake is disabled" }],
  }), { times: 1 });
  await page.goto("/");
  const composer = page.locator(".composer-box");
  await composer.locator("input").setInputFiles({ name, mimeType: "application/pdf", buffer: Buffer.from("pdf") });
  await expect(composer.getByText(/PDF uploads are disabled/)).toBeInViewport();
  await expect(composer.getByLabel("Send message")).toBeDisabled();
  expect(await composer.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  const picker = page.waitForEvent("filechooser");
  await composer.getByText("Replace file").click();
  await (await picker).setFiles({ name: "notes.md", mimeType: "text/markdown", buffer: Buffer.from("notes") });
  await expect(composer.getByText("notes.md", { exact: true })).toBeVisible();
  await expect(composer.getByRole("status")).toHaveCount(0);
  await expect(composer.getByText(/Ready to ask/)).toBeAttached();
  await expect(composer.getByText(name)).toHaveCount(0);
});

test("guest session details stay accessible on narrow screens", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 680 });
  await page.route("**/api/v1/auth/session", (route) => route.fulfill({ json: { google: true, authenticated: false } }));
  await page.goto("/");
  const details = page.getByText(/Chats and files clear when/);
  await expect(details).toBeHidden();
  await page.getByRole("button", { name: "Guest" }).click();
  await expect(details).toBeVisible();
  await expect(page.getByRole("link", { name: "Sign in with Google" })).toBeInViewport();
  await page.keyboard.press("Escape");
  await expect(details).toBeHidden();
});

test("previews a highlighted passage on mobile and checks claims on demand", async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 740 });
  await installAPI(page);
  const file = "Notes & examples.md";
  const answer = "The measured value was 17 [1].";
  const passage = "Observed: 17.";
  await page.route("**/api/v1/turns", (route) => json(route, {
    session_id: "trial", query: "What was measured?", answer, answer_mode: "document",
    generate: true, has_answer: true, streaming: false, top_k: 1, count: 1,
    results: [{ file_path: file, line_start: 151, text: passage, score: 1 }],
    citations: [{ file_path: file, source_sha: "abc", number: 1, line_start: 151, retrieval_rank: 1, chunk_index: 0, text: passage }],
    search_attempts: 2, retry_reason: "verify_previous_answer",
  }));
  let checks = 0;
  await page.route("**/api/v1/turns/verify", async (route) => {
    checks++;
    expect(route.request().postDataJSON()).toEqual({ session_id: "trial", query: "What was measured?", answer });
    await json(route, { claims: [{ text: "The measured value was 17", status: "supported", reason: "The values agree.", citations: [1] }] });
  });
  await page.route("**/api/v1/documents/preview?*", async (route) => {
    expect(Object.fromEntries(new URL(route.request().url()).searchParams)).toEqual({ file_path: file, source_sha: "abc" });
    await json(route, { text: `${passage}\n${"An earlier result.\n".repeat(149)}${passage}\n${"Later data.\n".repeat(100)}` });
  });
  await page.goto("/");
  await page.getByPlaceholder("Ask about your documents…").fill("What was measured?");
  await page.getByRole("button", { name: "Send message" }).click();
  const source = page.getByRole("link", { name: /^Source 1:/ });
  await source.click();
  const panel = page.getByRole("dialog", { name: "Document preview" });
  await expect(panel.getByRole("button", { name: "Jump to citation" })).toBeVisible();
  await expect(panel.locator("mark")).toBeInViewport();
  await expect(panel.locator("mark")).toHaveText(passage);
  expect(await panel.getByLabel("Document text").evaluate((el) => el.scrollTop)).toBeGreaterThan(1000);
  expect(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBeTruthy();
  await page.keyboard.press("Escape");
  await expect(panel).not.toBeVisible();
  await expect(source).toBeFocused();
  expect(checks).toEqual(0);
  await page.getByRole("button", { name: "Check claims" }).click();
  await expect(page.getByText("The values agree.")).toBeVisible();
  expect(checks).toEqual(1);
  await page.getByRole("button", { name: "View source 1" }).click();
  await expect(panel).toBeVisible();
  await panel.getByRole("button", { name: "Close preview" }).click();
  await page.getByText("Retrieval and generation details").click();
  await expect(page.getByText("2 searches · Rechecked previous answer")).toBeVisible();
});
