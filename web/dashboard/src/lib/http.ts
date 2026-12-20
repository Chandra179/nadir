const apiBase = import.meta.env.VITE_API_BASE ?? "";

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`${apiBase}${path}`, {
    ...init,
    ...(guestKey ? { credentials: "omit" as const } : {}),
    headers: {
      ...(init?.body instanceof FormData ? {} : { "Content-Type": "application/json" }),
      ...init?.headers,
      ...guestHeaders(),
    },
  });
  return readResponse<T>(response);
}

export async function readResponse<T>(response: Response): Promise<T> {
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event("nadir:signed-out"));
    let message = `Request failed (${response.status})`;
    try {
      const body = (await response.json()) as { error?: string };
      if (body.error) message = body.error;
    } catch {
      // Keep the status-based message when the server did not return JSON.
    }
    throw new Error(message);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

export function streamURL(path: string): string {
  return `${apiBase}${path}`;
}

// Scoped to this page only. Never put the key in a URL, cookie or web storage.
let guestKey = "";
let idleTimer: number | undefined;
const guestPath = "/api/v1/auth/guest";

export function guestHeaders(): Record<string, string> {
  if (!guestKey) return {};
  window.clearTimeout(idleTimer);
  idleTimer = window.setTimeout(() => window.dispatchEvent(new Event("nadir:signed-out")), 15 * 60 * 1000);
  return { "X-Nadir-Guest": guestKey };
}

export function isGuest() {
  return Boolean(guestKey);
}

export async function openGuest() {
  const { key } = await request<{ key: string }>(guestPath, { method: "POST", credentials: "omit" });
  if (!key) throw new Error("Guest workspace unavailable");
  guestKey = key;
  window.history.replaceState({}, "", "/");
}

export function closeGuest() {
  if (!guestKey) return;
  void fetch(streamURL(guestPath), {
    method: "DELETE", keepalive: true, credentials: "omit", headers: guestHeaders(),
  }).catch(() => { /* Idle expiry also handles a disconnected page. */ });
  window.clearTimeout(idleTimer);
  guestKey = "";
}
