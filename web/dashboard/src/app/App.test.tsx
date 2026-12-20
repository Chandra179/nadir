// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import App from "./App";

afterEach(() => vi.unstubAllGlobals());

it("offers Google login without requesting private data", async () => {
  const fetch = vi.fn().mockResolvedValue(Response.json({ google: true, authenticated: false }));
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  expect(await screen.findByRole("link", { name: "Sign in with Google" })).toHaveAttribute("href", "/api/v1/auth/google");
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
    return Response.json({ sessions: [] });
  });
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  (await screen.findByRole("button", { name: "Continue as guest" })).click();
  expect(await screen.findByText("Ask your documents")).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledWith("/api/v1/sessions", expect.objectContaining({
    credentials: "omit", headers: expect.objectContaining({ "X-Nadir-Guest": "temporary" }),
  }));
  expect(location.pathname).toBe("/");
  expect(JSON.stringify(localStorage)).not.toContain("temporary");
  expect(JSON.stringify(sessionStorage)).not.toContain("temporary");
  window.dispatchEvent(new Event("pagehide"));
  expect(fetch).toHaveBeenCalledWith("/api/v1/auth/guest", expect.objectContaining({
    method: "DELETE", keepalive: true, headers: { "X-Nadir-Guest": "temporary" },
  }));
});
