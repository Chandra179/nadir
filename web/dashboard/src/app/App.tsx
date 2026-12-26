import NadirMark from "../components/NadirMark";
import { useEffect, useState } from "react";
import WorkspacePage from "../features/workspace/WorkspacePage";
import { request, streamURL } from "../lib/http";

type Session = { google: boolean; authenticated: boolean };

export default function App() {
  const [session, setSession] = useState<Session | "failed" | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const expired = () => setSession({ google: true, authenticated: false });
    const restore = (event: PageTransitionEvent) => {
      if (event.persisted) window.location.reload();
    };
    window.addEventListener("pageshow", restore);
    window.addEventListener("nadir:signed-out", expired);
    void request<Session>("/api/v1/auth/session", { signal: controller.signal })
      .then((status) => {
        if (controller.signal.aborted) return;
        setSession(status);
      })
      .catch(() => {
        if (!controller.signal.aborted) setSession("failed");
      });
    return () => {
      controller.abort();
      window.removeEventListener("pageshow", restore);
      window.removeEventListener("nadir:signed-out", expired);
    };
  }, []);

  if (session && session !== "failed") {
    if (session.google === false || session.authenticated === true) {
      return <WorkspacePage google={session.google} />;
    }
    const failed = new URLSearchParams(location.search).get("login") === "failed";
    return (
      <main className="grid min-h-full place-items-center px-6 text-center">
        <section className="flex max-w-sm flex-col items-center gap-5">
          <NadirMark size={48} />
          <h1 className="text-3xl font-bold tracking-tight">Sign in to Nadir</h1>
          <p className="text-muted">Access your private documents and conversations.</p>
          {failed && <p role="alert" className="text-danger">Google sign-in didn’t finish. Please try again.</p>}
          <a href={streamURL("/api/v1/auth/google")} className="rounded-full bg-ink px-6 py-3 font-medium text-white hover:bg-accent-dark">
            Sign in with Google
          </a>
        </section>
      </main>
    );
  }

  return (
    <main className="grid min-h-full place-items-center px-6 text-center">
      <section className="max-w-sm">
        <h1 className="flex items-center justify-center gap-3 text-4xl font-bold tracking-tight"><NadirMark size={40} />Nadir</h1>
        {session === null ? (
          <p className="mt-4 text-sm" role="status">Opening your workspace…</p>
        ) : (
          <p className="mt-4 text-sm" role="alert">Couldn’t reach Nadir. <a href="/" className="underline">Try again</a></p>
        )}
      </section>
    </main>
  );
}
