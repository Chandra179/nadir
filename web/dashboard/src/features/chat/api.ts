import { request } from "../../lib/http";
import type { Claim, StartTurnRequest, Turn } from "../../lib/api-contract";

export function startTurn(body: StartTurnRequest): Promise<Turn> {
  return request<Turn>("/api/v1/turns", {
    method: "POST",
    body: JSON.stringify(body),
  });
}

export function cancelTurn(id: string): Promise<void> {
  return request<void>(`/api/v1/turns/${encodeURIComponent(id)}/cancel`, { method: "POST" });
}

export function checkClaims({ session_id, query, answer }: Turn, signal: AbortSignal) {
  return request<{ claims: Claim[] }>("/api/v1/turns/verify", {
    method: "POST", body: JSON.stringify({ session_id, query, answer }), signal,
  });
}

export function previewDocument(file_path: string, source_sha: string, signal: AbortSignal) {
  const params = new URLSearchParams({ file_path, source_sha });
  return request<{ text: string }>(`/api/v1/documents/preview?${params}`, { signal, cache: "no-store" });
}
