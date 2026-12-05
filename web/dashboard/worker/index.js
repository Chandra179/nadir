export default {
  fetch(request) {
    const { pathname } = new URL(request.url);
    if (pathname === "/api" || pathname.startsWith("/api/")) {
      return Response.json(
        { error: "The Nadir API is not available in this Worker build." },
        { status: 501, headers: { "Cache-Control": "no-store" } },
      );
    }
    return new Response("Not found", { status: 404 });
  },
};
