import createClient from "openapi-fetch";
import type { paths } from "./schema";

/** Typed client generated from api/openapi.yaml. Same origin as the board. */
export const api = createClient<paths>({ baseUrl: "" });

export class ApiError extends Error {
  readonly status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

/**
 * Turns an openapi-fetch result into data or a thrown ApiError carrying the
 * server's {error} message (every 4xx in the contract uses that shape).
 */
export async function unwrap<D>(
  p: Promise<{ data?: D; error?: unknown; response: Response }>,
): Promise<D> {
  const { data, error, response } = await p;
  if (!response.ok || error !== undefined) {
    const msg =
      error && typeof error === "object" && "error" in error && typeof error.error === "string"
        ? error.error
        : `${response.status} ${response.statusText || "request failed"}`;
    throw new ApiError(msg, response.status);
  }
  return data as D;
}

export function errorMessage(e: unknown): string {
  if (e instanceof Error) return e.message;
  return String(e);
}

/**
 * URL of a file inside an artifact folder. The path may contain slashes
 * (html/index.html), which an OpenAPI path parameter cannot express, so the
 * URL is built by hand with each segment encoded.
 */
export function artifactFileUrl(artifactId: number, path: string): string {
  const p = path
    .split("/")
    .filter(Boolean)
    .map(encodeURIComponent)
    .join("/");
  return `/api/artifacts/${artifactId}/files/${p}`;
}
