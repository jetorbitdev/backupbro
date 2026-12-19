import { $, $$, api, boot, busy, confirmDialog, errorMessage, readJson, setStatus, ApiError } from "./lib";
import { watchRuns } from "./live";

boot(() => {
  const data = readJson<{ active: string[] }>("page-data", { active: [] });
  const live = watchRuns(data.active.length > 0);
  const status = $("#jadwal-status");

  for (const btn of $$<HTMLButtonElement>("[data-run]")) {
    btn.addEventListener("click", () =>
      busy(btn, "Memulai…", async () => {
        try {
          await api("POST", `/api/jobs/${encodeURIComponent(btn.dataset.run ?? "")}/run`);
          setStatus(status, "Backup masuk antrean. Status diperbarui otomatis.", "ok");
          live.kick();
        } catch (err) {
          setStatus(status, err instanceof ApiError && err.code === "already_queued" ? "Jadwal ini sudah dalam antrean." : errorMessage(err), "err");
        }
      }),
    );
  }

  for (const btn of $$<HTMLButtonElement>("[data-delete]")) {
    btn.addEventListener("click", async () => {
      const yes = await confirmDialog({
        title: `Hapus jadwal ${btn.dataset.name ?? ""}?`,
        message: "Backup berikutnya tidak akan berjalan. Titik pemulihan yang sudah ada di storage tidak ikut terhapus dan tetap bisa dipulihkan dari Recovery Kit.",
        confirm: "Hapus jadwal",
        danger: true,
      });
      if (!yes) return;
      try {
        await api("DELETE", `/api/jobs/${encodeURIComponent(btn.dataset.delete ?? "")}`);
        location.reload();
      } catch (err) {
        setStatus(status, errorMessage(err), "err");
      }
    });
  }
});
