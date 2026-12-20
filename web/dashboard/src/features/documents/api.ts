import { guestHeaders, isGuest, openGuest, readResponse, request, streamURL } from "../../lib/http";
import type { DocumentsResponse, IngestResponse } from "../../lib/api-contract";

export function listDocuments(): Promise<DocumentsResponse> {
  return request<DocumentsResponse>("/api/v1/documents");
}

export async function ingestDocuments(files: File[], onProgress: (percent: number) => void): Promise<IngestResponse> {
  if (isGuest()) await openGuest();
  const form = new FormData();
  for (const file of files) form.append("files", file);
  // Fetch does not expose multipart upload progress. Keep a single import per batch.
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable && event.total) onProgress(Math.floor(100 * event.loaded / event.total));
    };
    xhr.upload.onload = () => onProgress(100);
    xhr.onerror = () => reject(new Error("Connection lost. Try uploading again."));
    xhr.onload = () => {
      if (xhr.status === 0 || xhr.status === 204) {
        reject(new Error("No import result received."));
        return;
      }
      resolve(readResponse<IngestResponse>(new Response(xhr.responseText, { status: xhr.status })));
    };
    xhr.open("POST", streamURL("/api/v1/documents"));
    for (const [name, value] of Object.entries(guestHeaders())) xhr.setRequestHeader(name, value);
    xhr.send(form);
  });
}
