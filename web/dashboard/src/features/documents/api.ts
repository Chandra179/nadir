import { guestHeaders, isGuest, openGuest, readResponse, request, streamURL } from "../../lib/http";
import type { DocumentsResponse, IngestResponse } from "../../lib/api-contract";

export function listDocuments(): Promise<DocumentsResponse> {
  return request<DocumentsResponse>("/api/v1/documents");
}

export async function ingestDocuments(files: File[], onIndexing: () => void): Promise<IngestResponse> {
  if (isGuest()) await openGuest();
  const form = new FormData();
  for (const file of files) form.append("files", file);
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    let indexing = false;
    xhr.upload.onload = () => {
      indexing = true;
      // XHR measures the total time since send(), including the upload.
      xhr.timeout = 10 * 60_000;
      onIndexing();
    };
    xhr.ontimeout = () => reject(new Error(indexing
      ? "Indexing timed out. Check your documents before retrying."
      : "Upload timed out. Try again."));
    xhr.onabort = () => reject(new Error("Upload cancelled."));
    xhr.onerror = () => reject(new Error("Connection lost. Try uploading again."));
    xhr.onload = () => {
      if (xhr.status === 0 || xhr.status === 204) {
        reject(new Error("No import result received."));
        return;
      }
      resolve(readResponse<IngestResponse>(new Response(xhr.responseText, { status: xhr.status })));
    };
    xhr.open("POST", streamURL("/api/v1/documents"));
    xhr.timeout = 120_000; // Match the API upload read timeout.
    for (const [name, value] of Object.entries(guestHeaders())) xhr.setRequestHeader(name, value);
    xhr.send(form);
  });
}
