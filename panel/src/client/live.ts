import { $$, api, h } from "./lib";
import { STATUS_LABEL, STATUS_TONE } from "../format";

interface RunLite {
  id: string;
  jobId: string;
  status: string;
}

/**
 * Polls /api/runs every 5 s, but only while something is queued or running, and
 * not while the tab is hidden. When everything has finished the page reloads so
 * the server-rendered numbers are fresh.
 */
export function watchRuns(startActive: boolean): { kick: () => void } {
  let timer: ReturnType<typeof setTimeout> | null = null;
  let sawActive = startActive;

  const paint = (active: Map<string, RunLite>) => {
    for (const row of $$<HTMLElement>("[data-job-id]")) {
      const r = active.get(row.dataset.jobId ?? "");
      const cell = row.querySelector(".js-status");
      const btn = row.querySelector<HTMLButtonElement>("[data-run]");
      if (btn) btn.disabled = !!r;
      if (!cell || !r) continue;
      const tone = STATUS_TONE[r.status] ?? "muted";
      cell.replaceChildren(h("span", { class: `pill pill-${tone}` }, STATUS_LABEL[r.status] ?? r.status));
    }
  };

  const tick = async () => {
    timer = null;
    if (document.hidden) return;
    try {
      const { runs } = await api<{ runs: RunLite[] }>("GET", "/api/runs?limit=20");
      const active = new Map<string, RunLite>();
      for (const r of runs) if ((r.status === "queued" || r.status === "running") && !active.has(r.jobId)) active.set(r.jobId, r);
      if (active.size > 0) {
        sawActive = true;
        paint(active);
        schedule();
      } else if (sawActive) {
        location.reload();
      }
    } catch {
      schedule();
    }
  };

  const schedule = () => {
    if (!timer) timer = setTimeout(tick, 5000);
  };

  document.addEventListener("visibilitychange", () => {
    if (!document.hidden && sawActive) void tick();
  });
  if (startActive) schedule();

  return {
    kick: () => {
      sawActive = true;
      if (timer) clearTimeout(timer);
      timer = setTimeout(tick, 1500);
    },
  };
}
