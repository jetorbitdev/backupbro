import { afterAll, expect, test } from "bun:test";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { EngineClient, EngineError } from "../src/engine";

const dir = mkdtempSync(join(tmpdir(), "bb-eng-"));
const socket = join(dir, "engine.sock");
writeFileSync(join(dir, "engine.token"), "abc123\n");
const server = Bun.serve({
  unix: socket,
  fetch: (req) =>
    req.headers.get("x-engine-token") === "abc123"
      ? Response.json({ path: new URL(req.url).pathname })
      : Response.json({ error: "token salah", code: "unauthorized" }, { status: 401 }),
});
afterAll(() => server.stop(true));

test("talks to the engine over the unix socket with the token from engine.token", async () => {
  const c = new EngineClient({ url: null, socket, tokenFile: join(dir, "engine.token") });
  expect(await c.get<{ path: string }>("/v1/health")).toEqual({ path: "/v1/health" });
});

test("missing socket becomes a friendly engine_unreachable error", async () => {
  const c = new EngineClient({ url: null, socket: join(dir, "tidak-ada.sock"), tokenFile: join(dir, "engine.token") });
  const err = await c.get("/v1/health").catch((e) => e);
  expect(err).toBeInstanceOf(EngineError);
  expect((err as EngineError).code).toBe("engine_unreachable");
  expect((err as EngineError).message).toContain("tidak bisa dihubungi");
});

test("engine errors keep their Indonesian message and code", async () => {
  const c = new EngineClient({ url: null, socket, tokenFile: join(dir, "tidak-ada.token") });
  const err = (await c.get("/v1/health").catch((e) => e)) as EngineError;
  expect(err.status).toBe(401);
  expect(err.code).toBe("unauthorized");
  expect(err.message).toBe("token salah");
});
