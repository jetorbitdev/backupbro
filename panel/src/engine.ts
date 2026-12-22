import { readFileSync } from "node:fs";
import { DOCKER_RUNTIME, unreachableMessage } from "./runtime";

export class EngineError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code: string,
    readonly body?: unknown,
  ) {
    super(message);
  }
  get unreachable(): boolean {
    return this.code === "engine_unreachable";
  }
}

export interface EngineOptions {
  url: string | null; // TCP base URL, e.g. http://127.0.0.1:8081
  socket: string; // unix socket path, used when url is null
  tokenFile: string;
  timeoutMs?: number;
  /** Shown when the engine cannot be reached; names the right log command. */
  unreachableMessage?: string;
}

export interface RawResponse {
  status: number;
  headers: Headers;
  body: ArrayBuffer;
}

export const UNREACHABLE_MESSAGE = unreachableMessage(DOCKER_RUNTIME);

export class EngineClient {
  private token: string | null = null;

  constructor(readonly opts: EngineOptions) {}

  private readToken(): string | null {
    try {
      const t = readFileSync(this.opts.tokenFile, "utf8").trim();
      return t || null;
    } catch {
      return null;
    }
  }

  private currentToken(force = false): string {
    if (force || !this.token) this.token = this.readToken();
    return this.token ?? "";
  }

  /** Low-level request; returns the raw response so the /api proxy can pass bodies through untouched. */
  async raw(
    method: string,
    path: string,
    body?: BodyInit | null,
    headers: Record<string, string> = {},
    timeoutMs = this.opts.timeoutMs ?? 30000,
  ): Promise<RawResponse> {
    const send = async (token: string) => {
      const url = (this.opts.url ?? "http://engine") + path;
      const init: RequestInit & { unix?: string } = {
        method,
        headers: { ...headers, "X-Engine-Token": token },
        body: body ?? undefined,
        signal: AbortSignal.timeout(timeoutMs),
        redirect: "manual",
      };
      if (!this.opts.url) init.unix = this.opts.socket;
      return fetch(url, init);
    };
    let res: Response;
    try {
      res = await send(this.currentToken());
      if (res.status === 401) {
        // The engine regenerates its token file on first start; pick up the new one once.
        const fresh = this.currentToken(true);
        await res.arrayBuffer().catch(() => undefined);
        res = await send(fresh);
      }
    } catch (err) {
      const timedOut = err instanceof Error && (err.name === "TimeoutError" || err.name === "AbortError");
      throw new EngineError(
        timedOut ? "Engine tidak menjawab dalam batas waktu. Coba lagi sebentar lagi." : (this.opts.unreachableMessage ?? UNREACHABLE_MESSAGE),
        timedOut ? 504 : 502,
        timedOut ? "engine_timeout" : "engine_unreachable",
      );
    }
    return { status: res.status, headers: res.headers, body: await res.arrayBuffer() };
  }

  async request<T>(method: string, path: string, json?: unknown, timeoutMs?: number): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    let body: string | undefined;
    if (json !== undefined) {
      headers["Content-Type"] = "application/json";
      body = JSON.stringify(json);
    }
    const res = await this.raw(method, path, body, headers, timeoutMs);
    const text = new TextDecoder().decode(res.body);
    let data: unknown = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch {
        data = null;
      }
    }
    if (res.status >= 400) {
      const e = (data ?? {}) as { error?: string; code?: string };
      throw new EngineError(e.error || `Engine menjawab dengan status ${res.status}.`, res.status, e.code || "engine_error", data);
    }
    return data as T;
  }

  get<T>(path: string): Promise<T> {
    return this.request<T>("GET", path);
  }

  post<T>(path: string, json?: unknown): Promise<T> {
    return this.request<T>("POST", path, json ?? {});
  }
}
