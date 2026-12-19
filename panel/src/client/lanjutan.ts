import { $, api, boot, busy, errorMessage, readJson, setStatus } from "./lib";

const num = (id: string) => Math.max(0, Math.round(Number(($(`#${id}`) as HTMLInputElement | null)?.value || 0)));
const val = (id: string) => (($(`#${id}`) as HTMLInputElement | null)?.value ?? "").trim();

boot(() => {
  const run = readJson<{ runId?: string; status?: string } | null>("page-data", null);
  if (run?.runId && (run.status === "queued" || run.status === "running")) {
    setTimeout(() => location.reload(), 5000);
  }

  $<HTMLButtonElement>("#save-settings")?.addEventListener("click", (e) => {
    const out = $("#settings-status");
    void busy(e.currentTarget as HTMLButtonElement, "Menyimpan…", async () => {
      const tz = val("s-tz");
      try {
        new Intl.DateTimeFormat("en-US", { timeZone: tz });
      } catch {
        setStatus(out, `Zona waktu "${tz}" tidak dikenal. Contoh yang benar: Asia/Jakarta.`, "err");
        return;
      }
      try {
        await api("PUT", "/api/settings", {
          hostname: val("s-hostname"),
          timezone: tz,
          limitUploadKiB: num("s-up"),
          limitDownloadKiB: num("s-down"),
          verify: { checkCron: val("s-check"), checkSubsetPercent: Math.min(100, num("s-subset")), restoreTestCron: val("s-rtest") },
        });
        setStatus(out, "Pengaturan tersimpan.", "ok");
      } catch (err) {
        setStatus(out, errorMessage(err), "err");
      }
    });
  });

  $<HTMLButtonElement>("#load-log")?.addEventListener("click", (e) => {
    const pre = $("#engine-log");
    void busy(e.currentTarget as HTMLButtonElement, "Memuat…", async () => {
      try {
        const r = await api<{ text: string }>("GET", "/api/logs?lines=500");
        if (pre) {
          pre.hidden = false;
          pre.textContent = r.text || "Log kosong.";
          pre.scrollTop = pre.scrollHeight;
        }
        setStatus($("#log-status"), "");
      } catch (err) {
        setStatus($("#log-status"), errorMessage(err), "err");
      }
    });
  });
});
