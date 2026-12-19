import { $, api, boot, busy, errorMessage, readJson, setStatus, ApiError } from "./lib";
import { watchRuns } from "./live";
import { describeTest, type TestResult } from "./notifytest";


boot(() => {
  const data = readJson<{ active: string[]; jobs: string[] }>("page-data", { active: [], jobs: [] });
  const live = watchRuns(data.active.length > 0);
  const status = $("#run-status");

  $<HTMLButtonElement>("#run-all")?.addEventListener("click", (e) => {
    const btn = e.currentTarget as HTMLButtonElement;
    void busy(btn, "Memulai…", async () => {
      let queued = 0;
      let already = 0;
      for (const id of data.jobs) {
        try {
          await api("POST", `/api/jobs/${encodeURIComponent(id)}/run`);
          queued++;
        } catch (err) {
          if (err instanceof ApiError && err.code === "already_queued") already++;
          else {
            setStatus(status, errorMessage(err), "err");
            return;
          }
        }
      }
      setStatus(status, queued ? `${queued} jadwal masuk antrean.` : already ? "Semua jadwal sudah dalam antrean." : "Tidak ada jadwal aktif.", "ok");
      live.kick();
    });
  });

  $<HTMLButtonElement>("#test-notify")?.addEventListener("click", (e) => {
    const out = $("#test-status");
    void busy(e.currentTarget as HTMLButtonElement, "Mengirim…", async () => {
      try {
        const r = await api<TestResult>("POST", "/api/notifications/test", {});
        const d = describeTest(r);
        setStatus(out, d.text, d.ok ? "ok" : "err");
      } catch (err) {
        setStatus(out, errorMessage(err), "err");
      }
    });
  });
});
