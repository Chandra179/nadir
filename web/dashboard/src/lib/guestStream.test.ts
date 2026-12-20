// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { GuestStream } from "./guestStream";
import { closeGuest, enterGuestMode, openGuest } from "./http";

afterEach(() => {
  closeGuest();
  vi.unstubAllGlobals();
});

it("streams guest tokens across chunk boundaries without leaking the key in the URL", async () => {
  vi.stubGlobal("EventSource", { CONNECTING: 0, OPEN: 1, CLOSED: 2 });
  const body = new ReadableStream({
    start(controller) {
      for (const part of ["id: 1\nevent: tok", "en\ndata: first\ndata: second\n", "\nid: 2\nevent: done\ndata: 1\n\n"]) {
        controller.enqueue(new TextEncoder().encode(part));
      }
      controller.close();
    },
  });
  const fetch = vi.fn().mockResolvedValueOnce(Response.json({ key: "temporary" }))
    .mockResolvedValueOnce(new Response(body)).mockResolvedValue(new Response());
  vi.stubGlobal("fetch", fetch);
  enterGuestMode();
  await openGuest();
  const source = new GuestStream("/events");
  const tokens: string[] = [];
  source.addEventListener("token", event => tokens.push((event as MessageEvent).data));
  await new Promise<void>((resolve, reject) => {
    source.onerror = () => reject(new Error("unexpected disconnect"));
    source.addEventListener("done", () => { source.close(); resolve(); });
  });
  expect(tokens).toEqual(["first\nsecond"]);
  expect(fetch).toHaveBeenCalledWith("/events", expect.objectContaining({
    credentials: "same-origin", headers: { "X-Nadir-Guest": "temporary" },
  }));
});
