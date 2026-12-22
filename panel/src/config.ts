import { join, resolve } from "node:path";
import { loadRuntime, type Runtime } from "./runtime";

export type AccessMode = "local" | "domain" | "private" | "public";

/** How the panel is reached, as chosen in the installer. Shown on Keamanan and Mulai. */
export interface Access {
  mode: AccessMode;
  listen: string;
  url: string | null;
  tls: { cert: string; key: string } | null;
}

export interface Config {
  listen: { hostname: string; port: number };
  access: Access;
  dataDir: string;
  engineUrl: string | null;
  engineSocket: string;
  engineTokenFile: string;
  version: string;
  runtime: Runtime;
}

export function parseListen(v: string): { hostname: string; port: number } {
  const m = /^\[?([^\]]*?)\]?:(\d+)$/.exec(v.trim());
  if (!m) return { hostname: "127.0.0.1", port: Number(v) || 8080 };
  return { hostname: m[1] || "127.0.0.1", port: Number(m[2]) };
}

const MODES: AccessMode[] = ["local", "domain", "private", "public"];

export function isLoopback(host: string): boolean {
  return /^(127\.|localhost$|::1$|\[::1\]$)/.test(host);
}

export function loadAccess(env: Record<string, string | undefined>, listen: { hostname: string; port: number }): Access {
  const tls = env.BB_TLS_CERT && env.BB_TLS_KEY ? { cert: env.BB_TLS_CERT, key: env.BB_TLS_KEY } : null;
  const asked = (env.BB_ACCESS ?? "").toLowerCase() as AccessMode;
  const mode: AccessMode = MODES.includes(asked) ? asked : isLoopback(listen.hostname) ? "local" : tls ? "public" : "private";
  return { mode, listen: `${listen.hostname}:${listen.port}`, url: env.BB_PUBLIC_URL?.replace(/\/+$/, "") || null, tls };
}

export function loadConfig(env: Record<string, string | undefined> = process.env): Config {
  const dataDir = resolve(env.BB_DATA || "/data");
  const listen = parseListen(env.BB_LISTEN || "127.0.0.1:8080");
  return {
    listen,
    access: loadAccess(env, listen),
    dataDir,
    engineUrl: env.BB_ENGINE_URL?.replace(/\/+$/, "") || null,
    engineSocket: join(dataDir, "run", "engine.sock"),
    engineTokenFile: join(dataDir, "engine.token"),
    version: process.env.BB_VERSION || "dev",
    runtime: loadRuntime(env),
  };
}
