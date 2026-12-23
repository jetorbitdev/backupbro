import type { FC } from "hono/jsx";
import type { Destination, Job, Run, Template } from "../types";
import { fmtDateTime } from "../format";
import { RunStatusCell } from "./beranda";
import { JobSchedule, JobSources } from "./forms";
import { AppLayout, PageHead, Pill, Soon, type PageCtx } from "./ui";

export const JadwalPage: FC<{ ctx: PageCtx; jobs: Job[]; destinations: Destination[]; templates: Template[]; runs: Run[] }> = ({ ctx, jobs, destinations, templates, runs }) => {
  const destName = new Map(destinations.map((d) => [d.id, d.name]));
  const active = new Map<string, Run>();
  for (const r of runs) if ((r.status === "queued" || r.status === "running") && !active.has(r.jobId)) active.set(r.jobId, r);
  const enabled = jobs.filter((j) => j.enabled);
  const destIds = [...new Set(jobs.map((j) => j.destinationId))];
  const sub =
    jobs.length === 0
      ? "Belum ada jadwal"
      : `${enabled.length} jadwal aktif · ${destIds.length === 1 ? `semua ke ${destName.get(destIds[0] ?? "") ?? "satu tujuan"}` : `ke ${destIds.length} tujuan`}`;
  const withHooks = jobs.filter((j) => j.hooks.before.trim() || j.hooks.after.trim());
  const usedIds = new Set(jobs.flatMap((j) => [j.destinationId, ...j.copyDestinationIds]));
  const noDelete = destinations.filter((d) => usedIds.has(d.id) && d.check && !d.check.error && (!d.check.canDelete || d.check.appendOnly)).map((d) => d.name);

  return (
    <AppLayout title="Jadwal backup" ctx={ctx} active="jadwal" script="jadwal" data={{ active: [...active.values()].map((r) => r.id) }} head={
<PageHead title="Jadwal backup" sub={sub}>
        <a href="#tambah" class="btn btn-primary">
          + Tambah jadwal
        </a>
      </PageHead>
}>

      <section aria-labelledby="daftar-jadwal" class="card">
        <h2 id="daftar-jadwal">Jadwal aktif</h2>
        {jobs.length === 0 ? (
          <p class="note mt-12">
            Belum ada jadwal. Pilih template di bawah, atau <a href="/wizard">jalankan wizard setup</a>.
          </p>
        ) : (
          <div class="table-wrap">
            <table class="table table-min-760">
              <thead>
                <tr>
                  <th scope="col">Nama</th>
                  <th scope="col">Jadwal</th>
                  <th scope="col">Retention</th>
                  <th scope="col">Terakhir</th>
                  <th scope="col">
                    <span class="sr-only">Aksi</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((j) => (
                  <tr data-job-id={j.id}>
                    <th scope="row">
                      <div>{j.name}</div>
                      <div class="cell-sub">
                        {j.description || j.template}
                        {destName.get(j.destinationId) ? ` · ke ${destName.get(j.destinationId)}` : ""}
                        {j.copyDestinationIds.length ? ` + ${j.copyDestinationIds.length} salinan` : ""}
                      </div>
                    </th>
                    <td>{j.schedule.label}</td>
                    <td>{j.retention.label}</td>
                    <td>
                      <div>{j.last ? fmtDateTime(j.last.at, ctx.tz, ctx.now) : "Belum pernah"}</div>
                      <div class="js-status mt-4">
                        <RunStatusCell job={j} active={active.get(j.id)} />
                      </div>
                      {j.last && j.last.status !== "success" ? (
                        <a class="xs strong" href={`/riwayat/${encodeURIComponent(j.last.runId)}`}>
                          Lihat log
                        </a>
                      ) : j.last?.warnings?.length ? (
                        <a class="xs strong" href={`/riwayat/${encodeURIComponent(j.last.runId)}`}>
                          Retention tidak berjalan, lihat log
                        </a>
                      ) : null}
                    </td>
                    <td class="act">
                      <div class="actions end">
                        <button type="button" class="btn" data-run={j.id} disabled={!!active.get(j.id)}>
                          Backup sekarang
                        </button>
                        <a class="btn" href={`/jadwal/${encodeURIComponent(j.id)}/ubah`} aria-label={`Ubah ${j.name}`}>
                          Ubah
                        </a>
                        <button type="button" class="btn btn-danger" data-delete={j.id} data-name={j.name} aria-label={`Hapus ${j.name}`}>
                          Hapus
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <div class="status-line mt-8" id="jadwal-status" role="status" aria-live="polite"></div>
        <p class="small muted mt-12">
          Restore point di luar retention dihapus otomatis setelah backup.
          {noDelete.length ? ` Retention tidak berjalan di ${noDelete.join(", ")} karena VM ini tidak bisa menghapus di sana, jadi restore point lama tetap tersimpan dan storage terus bertambah.` : ""}
        </p>
      </section>

      {withHooks.map((j) => (
        <section aria-labelledby={`hook-${j.id}`} class="card stack-md">
          <div class="row-between baseline">
            <h2 id={`hook-${j.id}`}>Langkah sebelum backup · {j.name}</h2>
            <a href={`/jadwal/${encodeURIComponent(j.id)}/ubah`} class="strong">
              Ubah
            </a>
          </div>
          <p class="small muted">BackupBro menjalankan perintah ini {j.hooks.after.trim() ? "sebelum dan sesudah" : "sebelum"} setiap backup jadwal ini.</p>
          {j.hooks.before.trim() ? <pre class="code">{j.hooks.before}</pre> : null}
          {j.hooks.after.trim() ? (
            <>
              <h3>Sesudah backup</h3>
              <pre class="code">{j.hooks.after}</pre>
            </>
          ) : null}
        </section>
      ))}

      <section id="tambah" aria-labelledby="tambah-h" class="card">
        <h2 id="tambah-h">Tambah jadwal dari template</h2>
        <p class="small muted mt-4">Template mengatur folder dan database untuk Anda. Semua bisa diubah setelahnya.</p>
        {destinations.length === 0 ? (
          <p class="note mt-12">
            Tambahkan tujuan backup dulu di halaman <a href="/tujuan/baru">Tujuan backup</a>.
          </p>
        ) : null}
        <div class="choice-grid md mt-12">
          {templates.map((t) =>
            t.available && destinations.length > 0 ? (
              <a class="choice sm" href={`/jadwal/baru?template=${encodeURIComponent(t.key)}`}>
                <span class="choice-title">{t.label}</span>
                {t.description ? <span class="choice-desc">{t.description}</span> : null}
              </a>
            ) : (
              <button type="button" class="choice sm" disabled>
                <span class="choice-title">
                  {t.label}
                  {!t.available ? <Soon /> : null}
                </span>
                {t.description ? <span class="choice-desc">{t.description}</span> : null}
              </button>
            ),
          )}
        </div>
      </section>
    </AppLayout>
  );
};

export interface JobEditData {
  job: Job | null;
  template: string;
  templates: Template[];
  discover: unknown;
  destinations: Destination[];
}

export const JobEditPage: FC<{ ctx: PageCtx; data: JobEditData }> = ({ ctx, data }) => {
  const title = data.job ? `Ubah ${data.job.name}` : `Jadwal baru${data.template ? ` · ${data.templates.find((t) => t.key === data.template)?.label ?? data.template}` : ""}`;
  return (
    <AppLayout title={title} ctx={ctx} active="jadwal" script="jobedit" data={data} head={
<PageHead title={title} sub={data.job ? "Perubahan berlaku mulai backup berikutnya." : "Isi apa yang dibackup, lalu jadwalnya."}>
        {data.job && !data.job.enabled ? <Pill tone="muted">Nonaktif</Pill> : null}
      </PageHead>
}>
      <JobSources runtime={ctx.runtime} withTemplates={false} />
      <JobSchedule withDestination withEnabled={!!data.job} />
      <div class="footer-nav">
        <a href="/jadwal" class="btn">
          Batal
        </a>
        <div class="row-tight">
          <span class="status-line" id="job-save-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn btn-primary" id="job-save">
            {data.job ? "Simpan perubahan" : "Simpan jadwal"}
          </button>
        </div>
      </div>
    </AppLayout>
  );
};
