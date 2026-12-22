import { describe, expect, test } from "bun:test";
import { DestConnect } from "../src/views/forms";
import { slug } from "../src/client/cfconnect";
import { DOCKER_RUNTIME } from "../src/runtime";

describe("Cloudflare R2 connect", () => {
  test("form contains the setup box with a prefilled token link", () => {
    const html = String(DestConnect({ runtime: DOCKER_RUNTIME }));
    expect(html).toContain('id="cf-connect"');
    expect(html).toContain('id="cf-token"');
    expect(html).toContain('id="cf-setup"');
    const href = html.match(/id="cf-token-link" href="([^"]+)"/)?.[1]?.replaceAll("&amp;", "&") ?? "";
    const url = new URL(href);
    expect(url.origin).toBe("https://dash.cloudflare.com");
    expect(url.searchParams.get("to")).toBe("/:account/api-tokens");
    expect(JSON.parse(url.searchParams.get("permissionGroupKeys")!)).toEqual([
      { key: "workers_r2", type: "edit" },
      { key: "account_api_tokens", type: "edit" },
    ]);
    // the setup token must never be treated as a stored secret field
    expect(html).not.toMatch(/id="cf-token"[^>]*data-secret/);
  });

  test("slug makes bucket-safe names", () => {
    expect(slug("backupbro-VPS Toko_01.local", 63)).toBe("backupbro-vps-toko-01-local");
    expect(slug("--x--")).toBe("x");
    expect(slug("a".repeat(50) + "-b", 40)).toHaveLength(40);
  });
});
