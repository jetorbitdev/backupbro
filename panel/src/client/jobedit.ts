import { $, api, boot, busy, errorMessage, readJson, setStatus } from "./lib";
import { mountSchedule, mountSources } from "./jobform";
import type { Destination, Discover, Job, Template } from "../types";

interface Data {
  job: Job | null;
  template: string;
  templates: Template[];
  discover: Discover;
  destinations: Destination[];
}

boot(() => {
  const data = readJson<Data | null>("page-data", null);
  if (!data) return;
  const sources = mountSources($("#job-sources")!, { templates: data.templates, discover: data.discover, initial: data.job, template: data.template, withTemplates: false });
  const schedule = mountSchedule($("#job-schedule")!, { initial: data.job, destinations: data.destinations });
  const status = $("#job-save-status");

  $<HTMLButtonElement>("#job-save")?.addEventListener("click", (e) => {
    const src = sources.collect();
    if (typeof src === "string") return setStatus(status, src, "err");
    const sch = schedule.collect();
    if (typeof sch === "string") return setStatus(status, sch, "err");
    const { secrets, ...rest } = src;
    const body = { ...rest, ...sch, secrets };
    void busy(e.currentTarget as HTMLButtonElement, "Menyimpan…", async () => {
      try {
        if (data.job) await api("PUT", `/api/jobs/${encodeURIComponent(data.job.id)}`, body);
        else await api("POST", "/api/jobs", body);
        location.href = "/jadwal";
      } catch (err) {
        setStatus(status, errorMessage(err), "err");
      }
    });
  });
});
