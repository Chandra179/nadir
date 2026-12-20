import NadirMark from "../components/NadirMark";
import { useEffect, useState } from "react";
import WorkspacePage from "../features/workspace/WorkspacePage";
import { closeGuest, openGuest, request, streamURL } from "../lib/http";

type Session = { guest?: boolean; google: boolean; authenticated: boolean };

export default function App() {
  const [session, setSession] = useState<Session | "failed" | null>(null);

  const [opening, setOpening] = useState(false);
  const [error, setError] = useState("");

  async function startGuest() {
    setOpening(true);
    setError("");
    try {
      await openGuest();
      setSession({ guest: true, authenticated: false, google: true });
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Could not open a guest workspace.");
    } finally {
      setOpening(false);
    }
  }

  useEffect(() => {
    const controller = new AbortController();
    const expired = () => {
      closeGuest();
      setSession({ google: true, authenticated: false });
    };
    const hide = () => {
      closeGuest();
    };
    const restore = (event: PageTransitionEvent) => {
      if (event.persisted) window.location.reload();
    };
    window.addEventListener("pagehide", hide);
    window.addEventListener("pageshow", restore);
    window.addEventListener("nadir:signed-out", expired);
    void request<Session>("/api/v1/auth/session", { signal: controller.signal })
      .then((status) => {
        if (!controller.signal.aborted) setSession(status);
      })
      .catch(() => {
        if (!controller.signal.aborted) setSession("failed");
      });
    return () => {
      controller.abort();
      window.removeEventListener("pagehide", hide);
      window.removeEventListener("pageshow", restore);
      window.removeEventListener("nadir:signed-out", expired);
    };
  }, []);

  if (session && session !== "failed" && (session.guest || !session.google || session.authenticated)) {
    return <WorkspacePage google={session.google && !session.guest} guest={session.guest} />;
  }

  return (
    <main className="grid min-h-full place-items-center px-6 text-center">
      <section className="max-w-sm">
        <h1 className="flex items-center justify-center gap-3 text-4xl font-bold tracking-tight"><NadirMark size={40} />Nadir</h1>
        {session === null ? (
          <p className="mt-4 text-sm" role="status">Opening your workspace…</p>
        ) : session === "failed" ? (
          <p className="mt-4 text-sm" role="alert">Couldn’t reach Nadir. <a href="/" className="underline">Try again</a></p>
        ) : (
          <>
            <p className="mt-4 text-sm text-muted">Sign in to open your private documents and chats.</p>
            {new URLSearchParams(location.search).get("login") === "failed" && (
              <p role="alert" className="mt-4 text-sm text-danger">Google sign-in didn’t finish. Please try again.</p>
            )}
            <a href={streamURL("/api/v1/auth/google")} className="mt-6 inline-block rounded-lg bg-accent-dark px-6 py-3 text-sm font-medium text-white hover:bg-accent-dark">
              Sign in with Google
            </a>
            <button type="button" disabled={opening} onClick={() => void startGuest()}
              className="mx-auto mt-3 block rounded-lg border border-line px-6 py-3 text-sm font-medium hover:bg-wash disabled:opacity-60">
              {opening ? "Opening…" : "Continue as guest"}
            </button>
            <p className="mt-3 text-xs text-muted">Guest files and chats clear on refresh, when you leave, or after 15 minutes of inactivity. AI providers process your content.</p>
            {error && <p role="alert" className="mt-3 text-sm text-danger">{error}</p>}
          </>
        )}
      </section>
    </main>
  );
}
