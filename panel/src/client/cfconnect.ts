import { $, api, busy, errorMessage, h, setStatus } from "./lib";

interface CFAccount {
  id: string;
  name: string;
}
interface CFInspect {
  accounts: CFAccount[];
  accountId: string;
  buckets: { name: string }[];
}
interface CFSetup {
  config: Record<string, unknown>;
  secrets: { accessKeyId: string; secretAccessKey: string };
  tokenName: string;
  createdBucket: boolean;
  lockDays: number;
  ready: boolean;
  messages: string[];
}

export interface CloudflareHooks {
  /** Folder in the bucket chosen in the main form (may be empty). */
  prefix(): string;
  /** Fill the main form with the new destination and run the connection test. */
  apply(config: Record<string, unknown>, secrets: { accessKeyId: string; secretAccessKey: string }, ready: boolean): void;
}

const NEW = "__new__";

export const slug = (s: string, max = 40): string =>
  s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, max)
    .replace(/-+$/, "");

/** Wires the "Hubungkan otomatis dengan Cloudflare" box (R2 only). */
export function mountCloudflare(root: HTMLElement, hostname: string, hooks: CloudflareHooks): { show(on: boolean): void } {
  const box = $("#cf-connect", root);
  if (!box) return { show: () => {} };
  const el = <T extends HTMLElement = HTMLInputElement>(id: string) => $<T>(`#${id}`, box)!;
  const token = el("cf-token");
  const accountSel = el<HTMLSelectElement>("cf-account");
  const accountId = el("cf-account-id");
  const bucketSel = el<HTMLSelectElement>("cf-bucket");
  const newBucket = el("cf-new-bucket");
  const jur = el<HTMLSelectElement>("cf-jur");
  const locationSel = el<HTMLSelectElement>("cf-location");
  const lockDays = el("cf-lock-days");
  const inspectStatus = el("cf-inspect-status");
  const setupStatus = el("cf-setup-status");
  const result = el("cf-result");
  let account = "";

  newBucket.value = slug(`backupbro-${hostname || "server"}`, 63) || "backupbro";

  const toggleNew = () => {
    const isNew = bucketSel.value === NEW;
    el("cf-new-bucket-field").hidden = !isNew;
    el("cf-location-field").hidden = !isNew;
  };
  bucketSel.addEventListener("change", toggleNew);

  const currentAccount = () => (!el("cf-account-field").hidden ? accountSel.value : !el("cf-account-id-field").hidden ? accountId.value.trim() : account);

  const inspect = async () => {
    const res = await api<CFInspect>("POST", "/api/cloudflare/r2/inspect", { token: token.value, accountId: currentAccount(), jurisdiction: jur.value });
    if (!res.accountId) {
      // several accounts: let the user pick, then read the buckets
      accountSel.replaceChildren(...(res.accounts ?? []).map((a) => h("option", { value: a.id }, `${a.name} (${a.id.slice(0, 8)}…)`)));
      el("cf-account-field").hidden = false;
      setStatus(inspectStatus, "Token ini bisa mengakses beberapa akun. Pilih akun, lalu tekan tombolnya lagi.");
      return;
    }
    account = res.accountId;
    const names = (res.buckets ?? []).map((b) => b.name);
    bucketSel.replaceChildren(h("option", { value: NEW }, "Buat bucket baru"), ...names.map((n) => h("option", { value: n }, n)));
    const suggested = newBucket.value;
    if (names.includes(suggested)) bucketSel.value = suggested;
    toggleNew();
    el("cf-step2").hidden = false;
    setStatus(inspectStatus, `Terhubung. ${names.length} bucket ditemukan.`, "ok");
  };

  el<HTMLButtonElement>("cf-inspect").addEventListener("click", (e) => {
    if (!token.value.trim()) return setStatus(inspectStatus, "Tempel token setup Cloudflare dulu.", "err");
    void busy(e.currentTarget as HTMLButtonElement, "Membaca…", async () => {
      setStatus(inspectStatus, "");
      try {
        await inspect();
      } catch (err) {
        const code = (err as { code?: string }).code;
        if (code === "cloudflare_account_needed") el("cf-account-id-field").hidden = false;
        setStatus(inspectStatus, errorMessage(err), "err");
      }
    });
  });
  // The bucket list is per jurisdiction.
  jur.addEventListener("change", () => {
    if (el("cf-step2").hidden) return;
    void inspect().catch((err) => setStatus(inspectStatus, errorMessage(err), "err"));
  });

  el<HTMLButtonElement>("cf-setup").addEventListener("click", (e) => {
    const isNew = bucketSel.value === NEW;
    const bucket = isNew ? newBucket.value.trim() : bucketSel.value;
    const days = Number(lockDays.value);
    if (!/^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$/.test(bucket)) return setStatus(setupStatus, "Nama bucket: 3–64 karakter huruf kecil, angka, atau minus.", "err");
    if (!Number.isInteger(days) || days < 0 || days > 3650) return setStatus(setupStatus, "Bucket lock harus 0–3650 hari.", "err");
    const prefix = hooks.prefix() || slug(hostname || "");
    void busy(e.currentTarget as HTMLButtonElement, "Menyiapkan…", async () => {
      setStatus(setupStatus, "Menyiapkan bucket dan key. Bisa makan waktu hingga satu menit.");
      try {
        const res = await api<CFSetup>("POST", "/api/cloudflare/r2/setup", {
          token: token.value,
          accountId: currentAccount(),
          jurisdiction: jur.value,
          bucket,
          create: isNew,
          locationHint: isNew ? locationSel.value : "",
          prefix,
          lockDays: days,
        });
        token.value = "";
        setStatus(setupStatus, "R2 siap.", "ok");
        result.replaceChildren(
          ...(res.messages ?? []).map((m) => h("div", { class: "small muted" }, m)),
          h(
            "div",
            { class: "banner banner-warn" },
            h("div", { class: "banner-text" }, "Hapus token ", h("strong", {}, "BackupBro setup"), " di dashboard Cloudflare (Manage account → API Tokens). BackupBro tidak menyimpannya, tapi token itu masih bisa membuat token lain."),
          ),
        );
        hooks.apply(res.config, res.secrets, res.ready);
      } catch (err) {
        setStatus(setupStatus, errorMessage(err), "err");
      }
    });
  });

  return {
    show(on: boolean) {
      box.hidden = !on;
    },
  };
}
