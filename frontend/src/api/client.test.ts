import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { apiDelete, apiGet, setUnauthorizedHandler } from "./client";

const fetchMock = vi.fn();
const originalFetch = globalThis.fetch;

beforeEach(() => {
  fetchMock.mockReset();
  globalThis.fetch = fetchMock as unknown as typeof fetch;
});

afterEach(() => {
  globalThis.fetch = originalFetch;
  setUnauthorizedHandler(null);
});

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("request body handling", () => {
  it("parses a JSON body", async () => {
    fetchMock.mockResolvedValue(jsonResponse({ ok: true }));
    await expect(apiGet<{ ok: boolean }>("/api/bookshelf")).resolves.toEqual({ ok: true });
  });

  // A handler may legitimately answer 204; that must resolve, not throw a
  // JSON syntax error that the caller cannot distinguish from a real failure.
  it("resolves undefined for a no-content response", async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }));
    await expect(apiDelete<void>("/api/prefill/abc")).resolves.toBeUndefined();
  });

  it("resolves undefined for an empty 200 body", async () => {
    fetchMock.mockResolvedValue(
      new Response("", { status: 200, headers: { "Content-Length": "0" } }),
    );
    await expect(apiDelete<void>("/api/prefill/abc")).resolves.toBeUndefined();
  });

  it("surfaces the server error message and schedules a session reset on 401", async () => {
    const reset = vi.fn();
    setUnauthorizedHandler(reset);
    fetchMock.mockResolvedValue(jsonResponse({ error: "invalid token" }, 401));

    await expect(apiGet("/api/bookshelf")).rejects.toMatchObject({
      status: 401,
      message: "invalid token",
    });
    // notifyUnauthorized coalesces into a microtask.
    await Promise.resolve();
    expect(reset).toHaveBeenCalledTimes(1);
  });
});
