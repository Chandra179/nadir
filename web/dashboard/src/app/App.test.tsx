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
