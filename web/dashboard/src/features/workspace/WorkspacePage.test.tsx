import { render, screen, waitFor } from "@testing-library/react";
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
    expect(screen.getByText("Retrieving relevant passages…")).toBeInTheDocument();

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
    await waitFor(() => expect(screen.queryByText("Retrieving relevant passages…")).not.toBeInTheDocument());
  });

  it("shows a partial import failure and attaches only the successful file", async () => {
    const user = userEvent.setup();
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/api/v1/documents") && init?.method === "POST") return Promise.resolve(jsonResponse({
        processed: 1, skipped: 0, failed: 1, removed: 0, names: ["good.md"], files: [
          { name: "good.md", status: "processed" }, { name: "bad.pdf", status: "failed", error: "PDF intake is disabled" },
        ],
      }));
      return Promise.resolve(jsonResponse({ enabled: true, sessions: [] }));
    }));
    const { container } = render(<WorkspacePage />);
    await user.click(screen.getByRole("button", { name: "Add files" }));
    await user.upload(container.querySelector('input[type="file"]') as HTMLInputElement, [
      new File(["note"], "good.md", { type: "text/markdown" }), new File(["pdf"], "bad.pdf", { type: "application/pdf" }),
    ]);
    expect(await screen.findByText(/bad.pdf: PDF intake is disabled/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Dismiss good.md" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Dismiss bad.pdf" })).not.toBeInTheDocument();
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
