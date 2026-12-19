import type { Auth } from "./auth";
import { MIN_PASSWORD } from "./auth";

export const USERNAME_RE = /^[A-Za-z0-9._-]{3,32}$/;

async function readStdin(): Promise<string> {
  const text = await new Response(Bun.stdin.stream()).text();
  return text.replace(/\r?\n$/, "");
}

/**
 * `bbpanel create-admin --username NAME` with the password on stdin, so it never
 * appears in argv or shell history. Creates the account, or resets its password
 * and signs out its sessions when it already exists. Used by install.sh.
 */
export async function createAdmin(auth: Auth, args: string[], readPassword: () => Promise<string> = readStdin): Promise<number> {
  let username = "admin";
  for (let i = 0; i < args.length; i++) {
    const a = args[i]!;
    if (a === "--username" || a === "-u") username = args[++i] ?? "";
    else if (a.startsWith("--username=")) username = a.slice("--username=".length);
  }
  if (!USERNAME_RE.test(username)) {
    console.error("Nama pengguna 3–32 karakter: huruf, angka, titik, garis bawah, atau tanda hubung.");
    return 2;
  }
  const password = await readPassword();
  if (password.length < MIN_PASSWORD) {
    console.error(`Password minimal ${MIN_PASSWORD} karakter.`);
    return 2;
  }
  const existing = auth.findUser(username);
  if (existing) {
    await auth.setPassword(existing.id, password);
    auth.deleteOtherSessions(existing.id, -1);
    console.log(`Password akun ${username} sudah diganti.`);
  } else {
    await auth.createUser(username, password);
    console.log(`Akun admin ${username} sudah dibuat.`);
  }
  auth.removeSetupToken();
  return 0;
}
