import { $, $$, api, boot, busy, confirmDialog, errorMessage, pollTask, renderTask, setStatus, ApiError } from "./lib";

boot(() => {
  const status = $("#tujuan-status");
  const card = (el: HTMLElement) => el.closest<HTMLElement>("[data-dest-id]");

  for (const btn of $$<HTMLButtonElement>("[data-check]")) {
    btn.addEventListener("click", () =>
      busy(btn, "Mengecek…", async () => {
        try {
          await api("POST", `/api/destinations/${encodeURIComponent(btn.dataset.check ?? "")}/check`);
          location.reload();
        } catch (err) {
          setStatus(status, errorMessage(err), "err");
        }
      }),
    );
  }

  const startTask = (btn: HTMLButtonElement, path: string, label: string, done: string) =>
    busy(btn, label, async () => {
      const box = card(btn)?.querySelector<HTMLElement>("[data-task-box]");
      try {
        const { taskId } = await api<{ taskId: string }>("POST", path);
        if (box) await pollTask(taskId, (t) => renderTask(box, t, done));
      } catch (err) {
        setStatus(status, errorMessage(err), "err");
      }
    });

  for (const btn of $$<HTMLButtonElement>("[data-verify]")) {
    btn.addEventListener("click", () => startTask(btn, `/api/destinations/${encodeURIComponent(btn.dataset.verify ?? "")}/verify`, "Memverifikasi…", "Verifikasi lolos. Data di storage utuh."));
  }
  for (const btn of $$<HTMLButtonElement>("[data-restore-test]")) {
    btn.addEventListener("click", () => startTask(btn, `/api/destinations/${encodeURIComponent(btn.dataset.restoreTest ?? "")}/restore-test`, "Menguji…", "Uji restore lolos."));
  }

  for (const btn of $$<HTMLButtonElement>("[data-delete]")) {
    btn.addEventListener("click", async () => {
      const yes = await confirmDialog({
        title: `Hapus tujuan ${btn.dataset.name ?? ""}?`,
        message: "BackupBro berhenti memakai tujuan ini. Data di storage tidak dihapus; Anda masih bisa membukanya dengan Recovery Kit.",
        confirm: "Hapus tujuan",
        danger: true,
      });
      if (!yes) return;
      try {
        await api("DELETE", `/api/destinations/${encodeURIComponent(btn.dataset.delete ?? "")}`);
        location.reload();
      } catch (err) {
        setStatus(status, err instanceof ApiError && err.code === "in_use" ? "Tujuan ini masih dipakai jadwal. Hapus atau pindahkan jadwalnya dulu." : errorMessage(err), "err");
      }
    });
  }
});
