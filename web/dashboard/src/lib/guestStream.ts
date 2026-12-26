import { guestHeaders, readResponse } from "./http";

// EventSource cannot send a page-specific authorization header. Read Nadir's
// LF-framed stream with fetch, including tokens split over multiple data lines.
export class GuestStream extends EventTarget {
  private controller = new AbortController();
  readyState: number = EventSource.CONNECTING;
  onerror: (() => void) | null = null;

  constructor(url: string) {
    super();
    void this.read(url).catch(() => {
      if (!this.controller.signal.aborted) {
        this.close();
        this.onerror?.();
      }
    });
  }

  close() {
    this.readyState = EventSource.CLOSED;
    this.controller.abort();
  }

  private async read(url: string) {
    const response = await fetch(url, {
      headers: guestHeaders(), credentials: "same-origin", signal: this.controller.signal,
    });
    if (!response.ok) await readResponse(response);
    if (!response.body) throw new Error("Missing event stream");
    this.readyState = EventSource.OPEN;
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let buffer = "";
    while (!this.controller.signal.aborted) {
      const { value, done } = await reader.read();
      if (done) throw new Error("Stream ended early");
      buffer += value;
      let end;
      while ((end = buffer.indexOf("\n\n")) >= 0) {
        if (this.controller.signal.aborted) return;
        const lines = buffer.slice(0, end).split("\n");
        buffer = buffer.slice(end + 2);
        const name = lines.find(line => line.startsWith("event: "))?.slice(7);
        if (!name) continue;
        const data = lines.filter(line => line.startsWith("data: ")).map(line => line.slice(6)).join("\n");
        const lastEventId = lines.find(line => line.startsWith("id: "))?.slice(4);
        this.dispatchEvent(new MessageEvent(name, { data, lastEventId }));
      }
    }
  }
}
