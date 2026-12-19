import { $, boot, busy, readJson } from "./lib";
import { mountConnect, mountPicker, NEXT_LABEL } from "./destform";
import { showStep } from "./steps";
import type { Destination } from "../types";

boot(() => {
  const data = readJson<{ mode: "new" | "edit"; destination?: Destination; hostname?: string }>("page-data", { mode: "new" });
  const connectRoot = $("#dest-connect")!;
  const saveBtn = $<HTMLButtonElement>("#d-save")!;

  if (data.mode === "edit" && data.destination) {
    const dest = data.destination;
    const conn = mountConnect(connectRoot, { initial: dest });
    saveBtn.disabled = false;
    saveBtn.addEventListener("click", () =>
      busy(saveBtn, "Menyimpan dan mengecek…", async () => {
        const d = await conn.save(dest.id);
        if (!d) return;
        if (d.check) conn.showCheck(d.check);
        if (!d.check || d.check.ok) location.href = "/tujuan";
      }),
    );
    return;
  }

  const conn = mountConnect(connectRoot, { hostname: data.hostname });
  const next = $<HTMLButtonElement>("[data-next]")!;
  const picker = mountPicker($("#dest-type-picker")!, (k) => {
    next.textContent = NEXT_LABEL[k];
  });
  next.addEventListener("click", () => {
    conn.setKind(picker.kind());
    showStep(1);
  });
  for (const b of document.querySelectorAll<HTMLButtonElement>("[data-back]")) b.addEventListener("click", () => showStep(0));
  conn.onTested((c) => {
    saveBtn.disabled = !c;
  });
  saveBtn.addEventListener("click", () =>
    busy(saveBtn, "Menyimpan…", async () => {
      const d = await conn.save();
      if (d) location.href = "/tujuan";
    }),
  );
});
