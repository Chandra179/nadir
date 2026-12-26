const apiBase = import.meta.env.VITE_API_BASE ?? "";

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  if (guest && !guest.key) await openGuest();
  const response = await fetch(`${apiBase}${path}`, {
    ...init,
    ...(guest ? { credentials: "same-origin" as const } : {}),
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

// Same-origin cookies let the request through the host proxy. The API routes
// guest requests by X-Nadir-Guest even when a session cookie is present.
// Scoped to this page only. Never put the key in a URL, cookie or web storage.
type Guest = { key?: string; opening?: Promise<void> };
let guest: Guest | undefined;
let idleTimer: number | undefined;
const guestPath = "/api/v1/auth/guest";

export function enterGuestMode() {
  guest = {};
  window.history.replaceState({}, "", "/");
}

export function guestHeaders(): Record<string, string> {
  if (!guest) return {};
  if (!guest.key) throw new Error("Guest workspace unavailable");
  window.clearTimeout(idleTimer);
  idleTimer = window.setTimeout(() => window.dispatchEvent(new Event("nadir:signed-out")), 15 * 60 * 1000);
  return { "X-Nadir-Guest": guest.key };
}

export function isGuest() {
  return Boolean(guest);
}

// Share one allocation across concurrent first requests, including uploads.
export async function openGuest() {
  const current = guest;
  if (!current || current.key) return;
  current.opening ??= createWorkspace(current).finally(() => { current.opening = undefined; });
  await current.opening;
  if (guest !== current) throw new Error("Guest workspace closed");
}

async function createWorkspace(current: Guest) {
  const response = await fetch(streamURL(guestPath), { method: "POST", credentials: "same-origin" });
  if (response.status === 403) {
    throw new Error("Guest access was blocked (403). Try again or sign in with Google.");
  }
  const { key } = await readResponse<{ key: string }>(response);
  if (!key) throw new Error("Guest workspace unavailable");
  if (guest !== current) {
    release(key);
    return;
  }
  current.key = key;
}

function release(key: string) {
  void fetch(streamURL(guestPath), {
    method: "DELETE", keepalive: true, credentials: "same-origin", headers: { "X-Nadir-Guest": key },
  }).catch(() => { /* Idle expiry also handles a disconnected page. */ });
}

export function closeGuest() {
  if (guest?.key) release(guest.key);
  window.clearTimeout(idleTimer);
  guest = undefined;
}
