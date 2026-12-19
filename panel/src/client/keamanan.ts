import { $, api, boot, busy, errorMessage, setStatus } from "./lib";

boot(() => {
  $<HTMLButtonElement>("#kit-confirm")?.addEventListener("click", (e) =>
    busy(e.currentTarget as HTMLButtonElement, "Menyimpan…", async () => {
      try {
        await api("POST", "/api/recovery-kit/confirm", {});
        location.reload();
      } catch (err) {
        setStatus($("#kit-status"), errorMessage(err), "err");
      }
    }),
  );
});
