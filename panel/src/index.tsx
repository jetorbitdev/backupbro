import { Auth } from "./auth";
import { createAdmin } from "./cli";
import { loadConfig } from "./config";
import { openDb } from "./db";
import { EngineClient } from "./engine";
import { createApp } from "./server";
import { unreachableMessage } from "./runtime";
import { join } from "node:path";

const config = loadConfig();
const db = openDb(join(config.dataDir, "panel.db"));
const auth = new Auth(db, config.dataDir);

// Compiled binaries and `bun src/index.tsx` both put user arguments from argv[2].
const command = process.argv[2];
if (command === "create-admin") {
  process.exit(await createAdmin(auth, process.argv.slice(3)));
} else if (command && command !== "serve") {
  console.error("pemakaian: bbpanel [serve | create-admin --username NAMA  (password dibaca dari stdin)]");
  process.exit(2);
}

const engine = new EngineClient({
  url: config.engineUrl,
  socket: config.engineSocket,
  tokenFile: config.engineTokenFile,
  unreachableMessage: unreachableMessage(config.runtime),
});
const app = createApp({ auth, engine, config, access: config.access, runtime: config.runtime });

auth.ensureSetupToken();
auth.cleanup();
setInterval(() => auth.cleanup(), 60 * 60 * 1000).unref();

const tls = config.access.tls;
const server = Bun.serve({
  hostname: config.listen.hostname,
  port: config.listen.port,
  maxRequestBodySize: 4 * 1024 * 1024,
  idleTimeout: 255, // destination tests and repository opens can take minutes
  ...(tls ? { tls: { cert: Bun.file(tls.cert), key: Bun.file(tls.key) } } : {}),
  fetch: (req, srv) => app.fetch(req, { server: srv }),
});

console.log(
  `[backupbro] Panel ${config.version} mendengarkan di ${tls ? "https" : "http"}://${config.access.listen} ` +
    `(akses: ${config.access.mode}, engine: ${config.engineUrl ?? config.engineSocket})`,
);

const stop = () => {
  server.stop();
  db.close();
  process.exit(0);
};
process.on("SIGTERM", stop);
process.on("SIGINT", stop);
