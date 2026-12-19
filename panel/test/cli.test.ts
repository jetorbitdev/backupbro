import { describe, expect, test } from "bun:test";
import { mkdtempSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Auth } from "../src/auth";
import { createAdmin } from "../src/cli";
import { loadAccess } from "../src/config";
import { describeAccess } from "../src/access";
import { openDb } from "../src/db";

function setup() {
  const dir = mkdtempSync(join(tmpdir(), "bbcli-"));
  const auth = new Auth(openDb(join(dir, "panel.db")), dir);
  return { dir, auth };
}

describe("create-admin", () => {
  test("creates the account and removes the setup code", async () => {
    const { dir, auth } = setup();
    auth.ensureSetupToken(() => {});
    expect(existsSync(join(dir, "setup.token"))).toBe(true);
    expect(await createAdmin(auth, ["--username", "budi"], async () => "password-panjang-1")).toBe(0);
    expect(auth.findUser("budi")).not.toBeNull();
    expect(existsSync(join(dir, "setup.token"))).toBe(false);
    expect((await auth.attempt("budi", "password-panjang-1", "1.2.3.4")).ok).toBe(true);
  });

  test("resets the password and signs out sessions of an existing account", async () => {
    const { auth } = setup();
    const u = await auth.createUser("admin", "password-lama-123");
    const token = auth.createSession(u.id, { userAgent: "x", via: "SSH tunnel", ip: "127.0.0.1" });
    expect(await createAdmin(auth, [], async () => "password-baru-456")).toBe(0);
    expect(auth.getSession(token)).toBeNull();
    expect((await auth.attempt("admin", "password-baru-456", "1.2.3.4")).ok).toBe(true);
  });

  test("rejects short passwords and bad usernames", async () => {
    const { auth } = setup();
    expect(await createAdmin(auth, ["--username", "a b"], async () => "password-panjang-1")).toBe(2);
    expect(await createAdmin(auth, [], async () => "pendek")).toBe(2);
    expect(auth.userCount()).toBe(0);
  });
});

describe("access", () => {
  test("defaults to local on loopback, public with TLS", () => {
    expect(loadAccess({}, { hostname: "127.0.0.1", port: 8080 }).mode).toBe("local");
    const pub = loadAccess({ BB_TLS_CERT: "/c", BB_TLS_KEY: "/k" }, { hostname: "0.0.0.0", port: 9898 });
    expect(pub.mode).toBe("public");
    expect(describeAccess(pub).safe).toBe(false);
    expect(loadAccess({}, { hostname: "100.64.0.5", port: 8080 }).mode).toBe("private");
    expect(loadAccess({ BB_ACCESS: "domain", BB_PUBLIC_URL: "https://b.example.com/" }, { hostname: "127.0.0.1", port: 8080 }).url).toBe("https://b.example.com");
  });
});

