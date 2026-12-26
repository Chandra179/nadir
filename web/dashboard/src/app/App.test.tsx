// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

import App from "./App";

afterEach(() => vi.unstubAllGlobals());

it("offers Google login without requesting private data", async () => {
  const fetch = vi.fn().mockResolvedValue(Response.json({ google: true, authenticated: false }));
  vi.stubGlobal("fetch", fetch);
  render(<App />);
  expect(await screen.findByRole("link", { name: "Sign in with Google" })).toHaveAttribute("href", "/api/v1/auth/google");
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("offers a retry when session status is unavailable", async () => {
  vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new Error("offline")));
  render(<App />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Try again");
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
