import { test, expect, type APIRequestContext } from "@playwright/test";

// This suite deliberately has no API mocks. It is opt-in because it mutates a
// staging Qdrant collection and calls the configured cloud providers.
const live = process.env.E2E_LIVE === "1";

async function requireReady(request: APIRequestContext) {
  const response = await request.get("/api/v1/ready");
  expect(response.status(), "full-stack dependencies must be ready").toBe(200);
}

test.describe("full-stack browser flows", () => {
  test("persists a generated session and replays its completed SSE stream", async ({ page, request }) => {
    test.skip(!live, "set E2E_LIVE=1 to run against Qdrant and hosted inference credentials");
    await requireReady(request);

    let sessionID = "";
    try {
      await page.goto("/");
      const composer = page.getByPlaceholder("Ask about your documents…");
      await composer.fill("What is the secant formula?");
      await page.locator('button[aria-label="Send message"]').click();

      await expect(page.locator(".nadir-turn-a p").first()).toHaveText(/\S+/, { timeout: 180_000 });
      await expect(page).toHaveURL(/\/sessions\/[^/]+/);
      sessionID = decodeURIComponent(new URL(page.url()).pathname.split("/").pop() ?? "");
      expect(sessionID).not.toBe("");

      const detailURL = `/api/v1/sessions/${encodeURIComponent(sessionID)}`;
      await expect.poll(async () => {
        const response = await request.get(detailURL);
        if (response.status() !== 200) return 0;
        const detail = await response.json() as { turns: unknown[] };
        return detail.turns.length;
      }, { timeout: 30_000 }).toBe(1);
      const detailResponse = await request.get(detailURL);
      expect(detailResponse.status()).toBe(200);
      const detail = await detailResponse.json() as { turns: Array<{ turn_id?: string; query: string }> };
      expect(detail.turns).toHaveLength(1);
      expect(detail.turns[0].query).toBe("What is the secant formula?");
      expect(detail.turns[0].turn_id).toBeTruthy();

      const replay = await request.get(`/api/v1/turns/${detail.turns[0].turn_id}/events`, {
        headers: { "Last-Event-ID": "1" },
      });
      expect([200, 204]).toContain(replay.status());
      if (replay.status() === 200) expect(await replay.text()).toContain("event: done");

      const citation = page.getByRole("link", { name: /^Source \d+:/ }).first();
      await expect(citation).toBeVisible();
      await citation.click();
      await expect(page.locator('section[aria-label="Answer sources"] pre:visible')).toHaveText(/\S+/);

      await page.reload();
      await expect(page.locator("#reader-inner").getByText("What is the secant formula?", { exact: true })).toBeVisible();
      await expect(page.locator(".nadir-turn-a p").first()).toHaveText(/\S+/, { timeout: 30_000 });
    } finally {
      if (!sessionID) sessionID = new URL(page.url()).pathname.match(/^\/sessions\/([^/]+)$/)?.[1] ?? "";
      if (sessionID) await request.delete(`/api/v1/sessions/${encodeURIComponent(sessionID)}`);
    }
  });

  test("rewrites a follow-up against an indexed staging corpus", async ({ request }) => {
    test.skip(!live, "set E2E_LIVE=1 with rewriting enabled and the secant corpus indexed");
    await requireReady(request);

    const first = await request.post("/api/v1/turns", {
      data: { query: "Explain the secant method", generate: false, skip_cache: true },
    });
    expect(first.status()).toBe(200);
    const initial = await first.json() as { session_id: string; count: number; error?: string };
    expect(initial.session_id).toBeTruthy();
    try {
      expect(initial.error).toBeUndefined();
      expect(initial.count).toBeGreaterThan(0);
      await expect.poll(async () => {
        const saved = await request.get(`/api/v1/sessions/${encodeURIComponent(initial.session_id)}`);
        if (!saved.ok()) return 0;
        const session = await saved.json() as { turns: unknown[] };
        return session.turns.length;
      }, { timeout: 15_000 }).toBe(1);
      const response = await request.post("/api/v1/turns", {
        data: {
          query: "When should it stop iterating?",
          session_id: initial.session_id,
          generate: false,
          skip_cache: true,
        },
      });
      expect(response.status()).toBe(200);
      const followup = await response.json() as { rewritten_query?: string; count: number; error?: string };
      expect(followup.error).toBeUndefined();
      expect(followup.rewritten_query).toMatch(/secant/i);
      expect(followup.count).toBeGreaterThan(0);
    } finally {
      await request.delete(`/api/v1/sessions/${encodeURIComponent(initial.session_id)}`);
    }
  });

  test("indexes a PDF through the hosted LlamaParse service", async ({ request }) => {
    test.skip(!live || process.env.E2E_PDF !== "1", "set E2E_LIVE=1 and E2E_PDF=1 with PDF_ENABLED=true");
    await requireReady(request);

    // Small one-page PDF payload. The API submits it for hosted parsing.
    const pdf = Buffer.from(
      "JVBERi0xLjQKMSAwIG9iago8PCAvVHlwZSAvQ2F0YWxvZyAvUGFnZXMgMiAwIFIgPj4KZW5kb2JqCjIgMCBvYmoKPDwgL1R5cGUgL1BhZ2VzIC9LaWRzIFszIDAgUl0gL0NvdW50IDEgPj4KZW5kb2JqCjMgMCBvYmoKPDwgL1R5cGUgL1BhZ2UgL1BhcmVudCAyIDAgUiAvTWVkaWFCb3ggWzAgMCA2MTIgNzkyXSAvUmVzb3VyY2VzIDQgMCBSIC9Db250ZW50cyA1IDAgUiA+PgplbmRvYmoKNCAwIG9iago8PCAvRm9udCA8PCAvRjEgNiAwIFIgPj4gPj4KZW5kb2JqCjUgMCBvYmoKPDwgL0xlbmd0aCA0NCA+PgpzdHJlYW0KQlQKL0YxIDI0IFRmCjEwMCA2MDAgVGQKKE5hZGlyIGxpdmUgdGVzdCkgVGoKRVQKZW5kc3RyZWFtCmVuZG9iago2IDAgb2JqCjw8IC9UeXBlIC9Gb250IC9TdWJ0eXBlIC9UeXBlMSAvQmFzZUZvbnQgL0hlbHZldGljYSA+PgplbmRvYmoKeHJlZgowIDcKMDAwMDAwMDAwMCA2NTUzNSBmIAowMDAwMDAwMDEwIDAwMDAwIG4gCjAwMDAwMDA2MyAwMDAwMCBuIAowMDAwMDAxMjIgMDAwMDAgbiAKMDAwMDAwMjQxIDAwMDAwIG4gCjAwMDAwMDMxMCAwMDAwMCBuIAowMDAwMDA0MDQgMDAwMDAgbiAKdHJhaWxlcgo8PCAvU2l6ZSA3IC9Sb290IDEgMCBSID4+CnN0YXJ0eHJlZQo0OTkKJSVFT0YK",
      "base64",
    );
    const response = await request.post("/api/v1/documents", {
      multipart: { files: { name: "nadir-live.pdf", mimeType: "application/pdf", buffer: pdf } },
    });
    expect(response.status()).toBe(200);
    const body = await response.json() as { processed: number; failed: number };
    expect(body).toMatchObject({ processed: 1, failed: 0 });
  });
});
