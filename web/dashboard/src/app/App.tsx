import NadirMark from "../components/NadirMark";
import { useEffect, useState } from "react";
import WorkspacePage from "../features/workspace/WorkspacePage";
import { closeGuest, enterGuestMode, request } from "../lib/http";

type Session = { guest?: boolean; loginFailed?: boolean; google: boolean; authenticated: boolean };

export default function App() {
  const [session, setSession] = useState<Session | "failed" | null>(null);

  const [generation, setGeneration] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    const expired = () => {
      closeGuest();
      enterGuestMode();
      setGeneration((value) => value + 1);
      setSession({ google: true, authenticated: false, guest: true });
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
        if (controller.signal.aborted) return;
        if (status.google && !status.authenticated) {
          const loginFailed = new URLSearchParams(location.search).get("login") === "failed";
          enterGuestMode();
          setSession({ ...status, guest: true, loginFailed });
        } else {
          setSession(status);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) setSession("failed");
      });
    return () => {
      controller.abort();
      closeGuest();
      window.removeEventListener("pagehide", hide);
      window.removeEventListener("pageshow", restore);
      window.removeEventListener("nadir:signed-out", expired);
    };
  }, []);

  if (session && session !== "failed") {
    return <WorkspacePage key={generation} google={session.google && !session.guest} guest={session.guest} loginFailed={session.loginFailed} />;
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
