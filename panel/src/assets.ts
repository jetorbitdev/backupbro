import { bundleClient } from "./bundle-macro" with { type: "macro" };
import css from "./static/app.css" with { type: "text" };

const scripts = {
  base: bundleClient("./client/base.ts"),
  beranda: bundleClient("./client/beranda.ts"),
  jadwal: bundleClient("./client/jadwal.ts"),
  jobedit: bundleClient("./client/jobedit.ts"),
  pulihkan: bundleClient("./client/pulihkan.ts"),
  pulihkanvm: bundleClient("./client/pulihkanvm.ts"),
  tujuan: bundleClient("./client/tujuan.ts"),
  destedit: bundleClient("./client/destedit.ts"),
  wizard: bundleClient("./client/wizard.ts"),
  notifikasi: bundleClient("./client/notifikasi.ts"),
  keamanan: bundleClient("./client/keamanan.ts"),
  lanjutan: bundleClient("./client/lanjutan.ts"),
  print: bundleClient("./client/print.ts"),
};

export type ScriptName = keyof typeof scripts;

interface Asset {
  body: string;
  type: string;
  hash: string;
}

const hash = (s: string) => Bun.hash(s).toString(36).slice(0, 10);

const assets = new Map<string, Asset>();
assets.set("app.css", { body: css, type: "text/css; charset=utf-8", hash: hash(css) });
for (const [name, body] of Object.entries(scripts)) {
  assets.set(`${name}.js`, { body, type: "text/javascript; charset=utf-8", hash: hash(body) });
}

export function getAsset(file: string): Asset | undefined {
  return assets.get(file);
}

/** URL with a content hash so the asset can be cached forever. */
export function assetUrl(file: string): string {
  const a = assets.get(file);
  return `/assets/${file}?v=${a?.hash ?? "0"}`;
}
