import { $, api, busy, errorMessage, setStatus } from "./lib";

interface AuthStart {
  sessionId: string;
  authUrl: string;
  expiresAt: string;
}

export interface DriveHooks {
  /** Optional own OAuth client, read from the advanced fields. */
  client(): { clientId: string; clientSecret: string };
  /** Called once a token is in the form; the caller runs the connection test. */
  connected(): void;
}

/** base64 of the rclone config blob for `rclone authorize "drive" <blob>`. */
export function authorizeBlob(clientId = "", clientSecret = ""): string {
  const cfg: Record<string, string> = { scope: "drive.file" };
  if (clientId) cfg.client_id = clientId;
  if (clientSecret) cfg.client_secret = clientSecret;
  return btoa(JSON.stringify(cfg));
}

/** Wires the Google Drive login box. Returns setters used by the edit form. */
export function mountDrive(root: HTMLElement, hooks: DriveHooks): { markSaved(on: boolean): void; openOwnClient(): void } {
  const box = $("#gd-connect", root);
  if (!box) return { markSaved: () => {}, openOwnClient: () => {} };
  const el = <T extends HTMLElement = HTMLInputElement>(id: string) => $<T>(`#${id}`, box)!;
  const state = el("gd-state");
  const startBtn = el<HTMLButtonElement>("gd-start");
  const startStatus = el("gd-start-status");
  const finishBox = el("gd-finish-box");
  const code = el("gd-code");
  const finishBtn = el<HTMLButtonElement>("gd-finish");
  const finishStatus = el("gd-finish-status");
  const reopen = el<HTMLAnchorElement>("gd-reopen");
  const token = el<HTMLTextAreaElement>("gd-token");
  const cmd = el("gd-cmd");
  let session = "";
  let saved = false;
  // A token only refreshes with the client that issued it.
  let loginClient: string | null = null;

  const setState = (text: string, tone: "ok" | "muted") => {
    state.textContent = text;
    state.className = `dot-status dot-${tone}`;
  };
  const refreshState = () => {
    if (token.value.trim()) setState("Terhubung", "ok");
    else if (saved) setState("Terhubung (tersimpan)", "ok");
    else setState("Belum terhubung", "muted");
    startBtn.textContent = token.value.trim() || saved ? "Login ulang dengan Google" : "Login dengan Google";
  };
  const refreshCmd = () => {
    const c = hooks.client();
    cmd.textContent = `rclone authorize "drive" "${authorizeBlob(c.clientId, c.clientSecret)}"`;
  };
  root.addEventListener("input", (e) => {
    const id = (e.target as HTMLElement).id;
    if (id === "g-client-id" || id === "g-client-secret") {
      refreshCmd();
      if (loginClient !== null && hooks.client().clientId !== loginClient) {
        token.value = "";
        loginClient = null;
        refreshState();
        setStatus(startStatus, "Client berubah. Tekan Login dengan Google lagi.", "err");
      }
    }
    if (id === "gd-token") refreshState();
  });
  refreshCmd();

  startBtn.addEventListener("click", () => {
    // Open the tab synchronously so popup blockers allow it, then point it at Google.
    const tab = window.open("about:blank", "_blank");
    void busy(startBtn, "Menyiapkan…", async () => {
      setStatus(startStatus, "");
      try {
        const r = await api<AuthStart>("POST", "/api/gdrive/auth/start", hooks.client());
        session = r.sessionId;
        reopen.href = r.authUrl;
        if (tab) {
          tab.opener = null;
          tab.location.href = r.authUrl;
        } else {
          setStatus(startStatus, "Browser memblokir tab baru. Pakai tautan Buka lagi halaman login.", "err");
        }
        finishBox.hidden = false;
        code.value = "";
        code.focus();
      } catch (err) {
        tab?.close();
        setStatus(startStatus, errorMessage(err), "err");
      }
    });
  });

  const finish = () =>
    busy(finishBtn, "Menghubungkan…", async () => {
      const v = code.value.trim();
      if (!v) return setStatus(finishStatus, "Tempel alamat dari address bar dulu.", "err");
      if (!session) return setStatus(finishStatus, "Tekan Login dengan Google dulu.", "err");
      try {
        const r = await api<{ token: string }>("POST", "/api/gdrive/auth/finish", { sessionId: session, redirectUrl: v });
        token.value = r.token;
        loginClient = hooks.client().clientId;
        session = "";
        code.value = "";
        finishBox.hidden = true;
        setStatus(finishStatus, "");
        setStatus(startStatus, "Akun Google terhubung.", "ok");
        refreshState();
        hooks.connected();
      } catch (err) {
        setStatus(finishStatus, errorMessage(err), "err");
      }
    });
  finishBtn.addEventListener("click", () => void finish());
  code.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void finish();
    }
  });
  // Pasting the address is the whole step, so finish right away.
  code.addEventListener("paste", () => setTimeout(() => /[?&]code=/.test(code.value) && void finish(), 0));

  return {
    openOwnClient() {
      const d = $<HTMLDetailsElement>("#gd-own-client", box);
      if (d) d.open = true;
    },
    markSaved(on) {
      saved = on;
      refreshState();
    },
  };
}
