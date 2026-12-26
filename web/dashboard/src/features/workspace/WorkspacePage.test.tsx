import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import WorkspacePage from "./WorkspacePage";

const jsonResponse = (body: unknown, status = 200) => new Response(JSON.stringify(body), {
  status,
  headers: { "Content-Type": "application/json" },
});

describe("WorkspacePage", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    window.history.replaceState({}, "", "/");
  });

  it("shows the submitted question while retrieval is still pending", async () => {
    const user = userEvent.setup();
    let resolveTurn: (response: Response) => void = () => {};
    const turnResponse = new Promise<Response>((resolve) => { resolveTurn = resolve; });
    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/v1/sessions")) {
        return Promise.resolve(jsonResponse({ enabled: true, sessions: [] }));
      }
      if (url.endsWith("/api/v1/turns")) return turnResponse;
      return Promise.resolve(jsonResponse({ error: "unexpected request" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<WorkspacePage />);
    const composer = await screen.findByPlaceholderText("Ask about your documents…");
    await user.type(composer, "What is the formula?");
    await user.click(screen.getByRole("button", { name: "Send message" }));

    expect(screen.getByText("What is the formula?")).toBeInTheDocument();
    expect(screen.getByText("Thinking…")).toBeInTheDocument();

    resolveTurn(jsonResponse({
      query: "What is the formula?",
      session_id: "session-1",
      top_k: 5,
      generate: true,
      results: [],
      count: 0,
      elapsed_ms: 10,
      from_cache: false,
      has_answer: false,
      streaming: false,
    }));
    await waitFor(() => expect(screen.queryByText("Thinking…")).not.toBeInTheDocument());
  });

  it("discards late submissions when navigating to a new chat", async () => {
    const user = userEvent.setup();
    let resolve!: (response: Response) => void;
    const pending = new Promise<Response>((done) => { resolve = done; });
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) =>
      String(input).endsWith("/turns") ? pending : jsonResponse({ enabled: true, sessions: [] })));
    render(<WorkspacePage />);
    const composer = screen.getByPlaceholderText("Ask about your documents…");
    await user.type(composer, "old question{Enter}");
    await user.click(screen.getByRole("button", { name: "New chat" }));
    await act(async () => resolve(jsonResponse({ query: "old question", session_id: "old", results: [], answer: "late answer" })));
    expect(screen.queryByText("late answer")).toBeNull();
    expect(screen.getByRole("button", { name: "Send message" })).toBeEnabled();
    expect(window.location.pathname).toBe("/");
  });

  it("offers retry when a stalled upload times out", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse({ enabled: true, sessions: [] })));
    const xhr = { upload: {}, open: vi.fn(), send: vi.fn(), timeout: 0, ontimeout: () => {} };
    vi.stubGlobal("XMLHttpRequest", class { constructor() { return xhr; } });
    const { container } = render(<WorkspacePage />);
    await user.upload(container.querySelector('input[type="file"]') as HTMLInputElement, new File(["pdf"], "notes.pdf"));
    expect(xhr.timeout).toBe(120_000);
    await act(async () => xhr.ontimeout());
    expect(screen.getByText(/Upload timed out/)).toBeVisible();
    expect(screen.queryByText("Uploading notes.pdf")).toBeNull();
    expect(screen.getByRole("button", { name: "Retry" })).toBeEnabled();
  });

  it("retries only the selected file after a lost connection", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse({ enabled: true, sessions: [] })));
    const xhr = {
      upload: {}, open: vi.fn(), send: vi.fn(), onerror: () => {}, onload: () => {},
      status: 200, responseText: JSON.stringify({ failed: 0, names: ["notes.pdf"] }),
    };
    vi.stubGlobal("XMLHttpRequest", class { constructor() { return xhr; } });
    const { container } = render(<WorkspacePage />);
    const file = new File(["pdf"], "notes.pdf", { type: "application/pdf" });
    await user.upload(container.querySelector('input[type="file"]') as HTMLInputElement, [
      file, new File(["text"], "other.md"),
    ]);
    await act(async () => xhr.onerror());
    await user.click(screen.getAllByRole("button", { name: "Retry" })[0]);
    expect(xhr.send).toHaveBeenCalledTimes(2);
    const sent = xhr.send.mock.calls[1][0].getAll("files");
    expect(sent).toHaveLength(1);
    expect(sent[0]).toBe(file);
    expect(screen.getByRole("button", { name: "Retry" })).toBeDisabled();
    await act(async () => xhr.onload());
    expect(screen.getByText(/Ready to ask/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Retry" })).toBeEnabled();
  });

  it("shows a partial import failure and attaches only the successful file", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse({ enabled: true, sessions: [] })));
    const xhr = {
      upload: { onload: () => {} },
      open: vi.fn(), send: vi.fn(), onload: () => {}, status: 200,
      responseText: JSON.stringify({
        processed: 1, skipped: 0, failed: 1, removed: 0, names: ["good.md"], files: [
          { name: "good.md", status: "processed" }, { name: "bad.pdf", status: "failed", error: "PDF intake is disabled" },
        ],
      }),
    };
    vi.stubGlobal("XMLHttpRequest", class { constructor() { return xhr; } });
    const { container } = render(<WorkspacePage />);
    await user.click(screen.getByRole("button", { name: "Add files" }));
    await user.upload(container.querySelector('input[type="file"]') as HTMLInputElement, [
      new File(["note"], "good.md", { type: "text/markdown" }), new File(["pdf"], "bad.pdf", { type: "application/pdf" }),
    ]);
    const send = screen.getByRole("button", { name: "Send message" });
    expect(send).toBeDisabled();
    expect(screen.getByText("bad.pdf").closest(".composer-box")).toBeTruthy();
    expect(screen.getAllByRole("status")).toHaveLength(2);
    expect(screen.getByText("Uploading bad.pdf")).toBeInTheDocument();
    act(() => xhr.upload.onload());
    expect(screen.getByText("Indexing bad.pdf")).toBeInTheDocument();
    act(() => xhr.onload());
    expect(await screen.findByText(/PDF uploads are disabled/)).toBeInTheDocument();
    expect(screen.getByText(/Ready to ask/)).toBeInTheDocument();
    expect(send).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Replace file" }));
    await user.upload(container.querySelector('input[type="file"]') as HTMLInputElement, new File(["text"], "new.md"));
    expect(screen.queryByText("bad.pdf")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Dismiss new.md" }));
    xhr.responseText = JSON.stringify({ processed: 1, failed: 0, names: ["new.md"] });
    await act(async () => xhr.onload());
    expect(screen.queryByText("new.md")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Dismiss good.md" })).toBeInTheDocument();
    expect(send).toBeEnabled();
  });
});

describe("Focus navigation", () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  function workspace(mobile = false) {
    const user = userEvent.setup();
    vi.stubGlobal("matchMedia", () => ({
      matches: mobile,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
    let refreshes = 0;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      if (String(input).endsWith("/api/v1/documents")) {
        return jsonResponse({ count: 1, documents: [{ file_path: `notes-${++refreshes}.md` }] });
      }
      return jsonResponse({ enabled: true, sessions: [{ id: "one", title: "Saved chat", turn_count: 1 }] });
    }));
    render(<WorkspacePage google />);
    return user;
  }

  it("keeps the draft and document controls available on the collapsed rail", async () => {
    const user = workspace();
    expect(await screen.findByText("Saved chat")).toBeVisible();
    expect(screen.queryByRole("banner")).not.toBeInTheDocument();
    const draft = screen.getByRole("textbox");
    await user.type(draft, "Keep this draft");
    await user.click(screen.getByRole("button", { name: "Collapse sidebar" }));
    expect(screen.queryByText("Saved chat")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Expand sidebar" })).toHaveAttribute("aria-expanded", "false");
    await user.click(screen.getByRole("button", { name: "Documents" }));
    expect(await screen.findByText("notes-1.md")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText("notes-2.md")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Close documents" }));
    await user.click(screen.getByRole("button", { name: "Chat history" }));
    expect(screen.getByText("Saved chat")).toBeVisible();
    expect(screen.getByRole("textbox")).toHaveValue("Keep this draft");
  });

  it("resizes by keyboard, respects bounds and restores the width after collapse", async () => {
    const user = workspace();
    const divider = screen.getByRole("separator", { name: "Resize sidebar" });
    divider.focus();
    await user.keyboard("{Home}{ArrowLeft}");
    expect(divider).toHaveAttribute("aria-valuenow", "208");
    await user.keyboard("{End}{ArrowRight}");
    expect(divider).toHaveAttribute("aria-valuenow", "420");
    await user.keyboard("{ArrowLeft}");
    await user.click(screen.getByRole("button", { name: "Collapse sidebar" }));
    expect(screen.queryByRole("separator")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Expand sidebar" }));
    expect(screen.getByRole("complementary")).toHaveStyle({ width: "412px" });
    const handle = screen.getByRole("separator");
    // jsdom has no pointer capture API. Dispatch the drag events on the handle.
    handle.setPointerCapture = vi.fn();
    await user.pointer([
      { target: handle, keys: "[MouseLeft>]", coords: { clientX: 412 } },
      { target: handle, coords: { clientX: 300 } },
      { target: handle, keys: "[/MouseLeft]", coords: { clientX: 300 } },
    ]);
    expect(handle.setPointerCapture).toHaveBeenCalled();
    expect(handle).toHaveAttribute("aria-valuenow", "300");
    expect(localStorage.getItem("nadir.sidebarWidth")).toBe("300");
    await user.dblClick(handle);
    expect(screen.getByRole("complementary")).toHaveStyle({ width: "264px" });
  });

  it("requires confirmation before deleting a saved chat", async () => {
    const user = workspace();
    const trash = await screen.findByRole("button", { name: "Delete chat Saved chat" });
    await user.click(trash);
    expect(screen.getByRole("dialog", { name: "Delete chat?" })).toHaveTextContent("Saved chat");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(fetch).not.toHaveBeenCalledWith(expect.anything(), expect.objectContaining({ method: "DELETE" }));
    await user.click(trash);
    await user.click(screen.getByRole("button", { name: "Delete" }));
    expect(fetch).toHaveBeenCalledWith(expect.stringContaining("/api/v1/sessions/one"), expect.objectContaining({ method: "DELETE" }));
  });

  it("opens a mobile drawer and dismisses it for settings and new chats", async () => {
    const user = workspace(true);
    const open = screen.getByRole("button", { name: "Open sidebar" });
    expect(screen.queryByRole("complementary")).not.toBeInTheDocument();
    await user.click(open);
    expect(screen.getByRole("dialog", { name: "Navigation" })).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Open settings" }));
    expect(screen.queryByRole("dialog", { name: "Navigation" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign out" })).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Close settings" }));
    await user.click(open);
    await user.click(screen.getByRole("button", { name: "New chat" }));
    expect(open).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("heading", { name: "Ask your documents" })).toBeVisible();
  });
});
