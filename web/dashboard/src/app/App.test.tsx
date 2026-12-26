// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import App from "./App";

afterEach(() => vi.unstubAllGlobals());

it("offers Google login without requesting private data", async () => {
  const fetch = vi.fn().mockResolvedValue(Response.json({ google: true, authenticated: false }));
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  expect(await screen.findByRole("link", { name: "Sign in with Google" })).toHaveAttribute("href", "/api/v1/auth/google");
  expect(screen.getByRole("textbox", { name: "Ask Nadir" })).toBeEnabled();
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("offers a retry when session status is unavailable", async () => {
  vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("offline")));
  render(<App />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Try again");
});

it("opens a page-only guest workspace and releases it on exit", async () => {
  const fetch = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith("/auth/session")) return Response.json({ google: true, authenticated: false });
    if (url.endsWith("/auth/guest") && init?.method === "POST") return Response.json({ key: "temporary" });
    if (url.endsWith("/turns")) return Response.json({ query: "Hello", session_id: "one", results: [], answer: "Hi there", has_answer: true });
    return Response.json({ sessions: [] });
  });
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  await userEvent.type(await screen.findByRole("textbox"), "Hello{Enter}");
  expect(await screen.findByText("Hi there")).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledWith("/api/v1/auth/guest", expect.objectContaining({
    method: "POST", credentials: "same-origin",
  }));
  expect(fetch).toHaveBeenCalledWith("/api/v1/turns", expect.objectContaining({
    credentials: "same-origin", headers: expect.objectContaining({ "X-Nadir-Guest": "temporary" }),
  }));
  expect(fetch).toHaveBeenCalledWith("/api/v1/sessions", expect.objectContaining({
    credentials: "same-origin", headers: expect.objectContaining({ "X-Nadir-Guest": "temporary" }),
  }));
  expect(location.pathname).toBe("/");
  expect(JSON.stringify(localStorage)).not.toContain("temporary");
  expect(JSON.stringify(sessionStorage)).not.toContain("temporary");
  window.dispatchEvent(new Event("pagehide"));
  expect(fetch).toHaveBeenCalledWith("/api/v1/auth/guest", expect.objectContaining({
    method: "DELETE", keepalive: true, credentials: "same-origin", headers: { "X-Nadir-Guest": "temporary" },
  }));
});

it("keeps the first message editable when guest setup fails", async () => {
  const fetch = vi.fn().mockResolvedValueOnce(Response.json({ google: true, authenticated: false }))
    .mockResolvedValueOnce(new Response(null, { status: 403 }));
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  const composer = await screen.findByRole("textbox");
  await userEvent.type(composer, "Hello{Enter}");
  expect(await screen.findByRole("alert")).toHaveTextContent("403");
  expect(composer).toHaveValue("Hello");
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("keeps signed-in visitors in their private workspace", async () => {
  const fetch = vi.fn().mockResolvedValueOnce(Response.json({ google: true, authenticated: true }))
    .mockResolvedValueOnce(Response.json({ sessions: [] }));
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  expect(await screen.findByText("Ask your documents")).toBeInTheDocument();
  await waitFor(() => expect(fetch.mock.calls.map(([url]) => url)).toEqual(["/api/v1/auth/session", "/api/v1/sessions"]));
  expect(screen.queryByRole("link", { name: "Sign in with Google" })).toBeNull();
});
