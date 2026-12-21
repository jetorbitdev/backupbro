import type { Access } from "../config";
import { describeAccess } from "../access";
import type { FC } from "hono/jsx";
import type { JobSummary, Overview, Run } from "../types";
import { fmtAgo, fmtBytes, fmtDateTime, fmtDateTimeInline, fmtDay, fmtDuration, fmtTime, STATUS_LABEL, weekdayLong, weekdayOfDate } from "../format";
import { AppLayout, Banner, Icon, PageHead, Pill, StatusPill, TopLayout, type PageCtx } from "./ui";

/** "Hari ini, 06:00" for today/yesterday, otherwise "2 hari lalu". */
export function fmtWhen(v: string | null | undefined, ctx: PageCtx): string {
  if (!v) return "Belum pernah";
  const day = fmtDay(v, ctx.tz, ctx.now);
  return day === "Hari ini" || day === "Kemarin" ? fmtDateTime(v, ctx.tz, ctx.now) : fmtAgo(v, ctx.tz, ctx.now);
}

export const RunStatusCell: FC<{ job: Pick<JobSummary, "id" | "enabled" | "last">; active?: Run }> = ({ job, active }) => {
  if (active) return <StatusPill status={active.status} />;
  if (!job.enabled) return <Pill tone="muted">Nonaktif</Pill>;
  return <StatusPill status={job.last?.status} />;
};

const PROTECTION_ICON: Record<string, string> = { ok: "shield", warning: "shieldAlert", danger: "shieldAlert", unconfigured: "shieldOff" };

export const BerandaPage: FC<{ ctx: PageCtx; ov: Overview; runs: Run[] }> = ({ ctx, ov, runs }) => {
  const active = new Map<string, Run>();
  for (const r of runs) if ((r.status === "queued" || r.status === "running") && !active.has(r.jobId)) active.set(r.jobId, r);
  const last = ov.lastRun;
  const lastTone = last?.status === "success" ? "ok" : last?.status === "failed" ? "danger" : "";
  const days = ov.history.days;
  const lf = ov.history.lastFailure;
  const hc = ov.notifications.find((n) => n.key === "healthchecks");
  const enabledJobs = ov.jobs.filter((j) => j.enabled);

  return (
    <AppLayout title="Beranda" ctx={ctx} active="beranda" script="beranda" data={{ active: [...active.values()].map((r) => r.id), jobs: enabledJobs.map((j) => j.id) }} head={
<PageHead title="Beranda" sub={[ov.host.hostname, ov.host.os].filter(Boolean).join(" · ")}>
        <div class="row-tight">
          <span class="status-line" id="run-status" role="status" aria-live="polite"></span>
          <button type="button" class="btn btn-primary" id="run-all" disabled={enabledJobs.length === 0}>
            Backup sekarang
          </button>
        </div>
      </PageHead>
}>

      {ov.recoveryKit.due ? (
        <Banner
          tone="warn"
          action={
            <a class="btn btn-warn" href="/keamanan#rk">
              Cek Recovery Kit
            </a>
          }
        >
          <strong>{ov.recoveryKit.confirmedAt ? `Recovery Kit terakhir dikonfirmasi ${ov.recoveryKit.daysAgo ?? "lebih dari 90"} hari lalu.` : "Recovery Kit belum pernah dikonfirmasi."}</strong> Pastikan file itu masih ada di laptop, password manager, atau email pribadi Anda. Tanpa Recovery Kit, backup tidak bisa dibuka saat VM ini rusak.
        </Banner>
      ) : null}

      <section aria-label="Status perlindungan" class={`card protection protection-${ov.protection.state}`}>
        <div class="protection-icon">
          <Icon name={PROTECTION_ICON[ov.protection.state] ?? "shield"} size={28} />
        </div>
        <div class="protection-body">
          <div class="protection-title">{ov.protection.title}</div>
          <div class="protection-msg">{ov.protection.message}</div>
        </div>
        {ov.protection.immutable ? (
          <Pill tone="ok" large>
            <Icon name="lock" size={14} stroke={2.2} />
            Tahan ransomware
          </Pill>
        ) : ov.protection.state === "unconfigured" ? (
          <a class="btn btn-primary" href="/wizard">
            Mulai setup
          </a>
        ) : null}
      </section>

      <div class="stats">
        <div class="stat">
          <div class="stat-label">Backup terakhir</div>
          <div class="stat-value">{last ? fmtDateTime(last.startedAt, ctx.tz, ctx.now) : "Belum ada"}</div>
          <div class={`stat-note ${lastTone}`}>{last ? [STATUS_LABEL[last.status] ?? last.status, last.jobName, last.durationMs ? fmtDuration(last.durationMs) : ""].filter(Boolean).join(" · ") : "Jalankan backup pertama dari tombol di atas"}</div>
        </div>
        <div class="stat">
          <div class="stat-label">Backup berikutnya</div>
          <div class="stat-value">{ov.nextRun ? fmtDateTime(ov.nextRun.at, ctx.tz, ctx.now) : "Tidak ada"}</div>
          <div class="stat-note">{ov.nextRun ? `${ov.nextRun.jobName} · ${ov.nextRun.activeJobs} jadwal aktif` : "Belum ada jadwal aktif"}</div>
        </div>
        <div class="stat">
          <div class="stat-label">Titik pemulihan</div>
          <div class="stat-value">{ov.restorePoints.count} tersedia</div>
          <div class="stat-note">
            Dari {ov.restorePoints.jobs} jadwal · {fmtBytes(ov.restorePoints.bytes)} terpakai
          </div>
        </div>
        <div class="stat">
          <div class="stat-label">Tujuan backup</div>
          <div class="stat-value">{ov.primaryDestination?.name ?? "Belum ada"}</div>
          <div class="stat-note">{ov.primaryDestination?.detail ?? <a href="/tujuan/baru">Tambah tujuan</a>}</div>
        </div>
      </div>

      <section aria-labelledby="riwayat" class="card">
        <div class="row-between baseline">
          <h2 id="riwayat">Riwayat 7 hari terakhir</h2>
          <div class="small muted">
            {ov.history.success} berhasil · {ov.history.failed} gagal
          </div>
        </div>
        <div class="bars">
          {days.map((d, i) => {
            const isToday = i === days.length - 1;
            const label = isToday ? "Hari ini" : weekdayOfDate(d.date);
            const cls = d.failed > 0 ? (d.success > 0 ? "bar-failed" : "bar-failed") : d.success > 0 ? "" : "bar-none";
            const sr = `${isToday ? "Hari ini" : weekdayOfDate(d.date, true)}: ${d.success} berhasil, ${d.failed} gagal`;
            return (
              <div class="bar-day" title={sr}>
                <div class={`bar ${cls}`} aria-hidden="true"></div>
                <div class={`bar-label${d.failed > 0 ? " failed" : ""}`}>
                  {label}
                  {d.failed > 0 ? " · gagal" : ""}
                </div>
                <span class="sr-only">{sr}</span>
              </div>
            );
          })}
        </div>
        {lf ? (
          <div class="note mt-16">
            <strong>
              {lf.jobName} gagal {fmtDay(lf.at, ctx.tz, ctx.now) === "Hari ini" ? "hari ini" : fmtDay(lf.at, ctx.tz, ctx.now) === "Kemarin" ? "kemarin" : weekdayLong(lf.at, ctx.tz)} {fmtTime(lf.at, ctx.tz)}
            </strong>{" "}
            karena {lf.error || "kesalahan yang tidak diketahui"}. {lf.recovered ? "Jadwal yang sama sudah berhasil lagi setelahnya, jadi peringatannya ditutup otomatis." : "Belum ada backup yang berhasil setelahnya. Cek log lalu jalankan ulang."}{" "}
            <a href={`/riwayat/${encodeURIComponent(lf.runId)}`}>Lihat log</a>
          </div>
        ) : ov.history.success + ov.history.failed === 0 ? (
          <div class="note mt-16">Belum ada backup dalam 7 hari terakhir.</div>
        ) : null}
      </section>

      <section aria-labelledby="aturan" class="card stack">
        <div class="row-between baseline">
          <h2 id="aturan">Aturan 3-2-1-1-0</h2>
          <div class="rule-score">
            {ov.rule32110.score} dari {ov.rule32110.max} terpenuhi
          </div>
        </div>
        <div class="grid-tiles">
          {ov.rule32110.items.map((it) => (
            <div class="tile">
              <div class="row-tight">
                <Icon name={it.ok ? "check" : "x"} size={18} stroke={2.4} color={it.ok ? "#067647" : "#B42318"} />
                <span class="strong">{it.label}</span>
                <span class="sr-only">{it.ok ? "terpenuhi" : "belum terpenuhi"}</span>
              </div>
              <div class="tile-note">{it.detail}</div>
            </div>
          ))}
        </div>
        <p class="small muted">
          3 salinan data, di 2 jenis media, 1 di luar VM, 1 tidak bisa dihapus, dan 0 error saat diuji. <a href="/tujuan">Atur tujuan backup</a>
        </p>
      </section>

      <div class="row">
        <section aria-labelledby="jadwal" class="card col-2">
          <div class="row-between">
            <h2 id="jadwal">Jadwal backup</h2>
            <a href="/jadwal#tambah" class="strong">
              + Tambah jadwal
            </a>
          </div>
          {ov.jobs.length === 0 ? (
            <p class="note mt-12">Belum ada jadwal. <a href="/jadwal#tambah">Buat jadwal pertama</a>.</p>
          ) : (
            <div class="table-wrap">
              <table class="table table-min-520" id="jobs-table">
                <thead>
                  <tr>
                    <th scope="col">Nama</th>
                    <th scope="col">Jadwal</th>
                    <th scope="col">Terakhir</th>
                    <th scope="col">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {ov.jobs.map((j) => (
                    <tr data-job-id={j.id}>
                      <th scope="row">
                        <div>
                          <a href={`/jadwal/${encodeURIComponent(j.id)}/ubah`} class="strong">
                            {j.name}
                          </a>
                        </div>
                        <div class="cell-sub">{j.sourcesLabel || j.description}</div>
                      </th>
                      <td>{j.schedule.label}</td>
                      <td>{fmtWhen(j.last?.at, ctx)}</td>
                      <td class="js-status">
                        <RunStatusCell job={j} active={active.get(j.id)} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>

        <section aria-labelledby="pantau" class="card col-1 stack-md">
          <h2 id="pantau">Notifikasi &amp; pemantauan</h2>
          {ov.notifications.length === 0 ? <p class="small muted">Belum ada kanal notifikasi.</p> : null}
          {ov.notifications.map((n) => (
            <div class="kv-line">
              <span>{n.label}</span>
              <span class={n.enabled ? "text-ok strong" : "muted"}>{n.detail || (n.enabled ? "Aktif" : "Nonaktif")}</span>
            </div>
          ))}
          {hc?.enabled ? (
            <div class="note">
              {hc.lastPingAt ? `Layanan pemantau menerima ping terakhir ${fmtDateTimeInline(hc.lastPingAt, ctx.tz, ctx.now)}. ` : "Belum ada ping yang terkirim. "}
              Kalau ping berhenti masuk, Anda dikirimi alert meski VM ini mati.
            </div>
          ) : (
            <div class="note">
              Pasang dead man's switch supaya Anda tetap dikabari saat VM ini mati. <a href="/notifikasi">Atur</a>
            </div>
          )}
          <div class="row-tight">
            <button type="button" class="link-btn" id="test-notify">
              Kirim notifikasi uji
            </button>
            <a href="/notifikasi" class="strong">
              Atur notifikasi
            </a>
          </div>
          <div class="status-line" id="test-status" role="status" aria-live="polite"></div>
        </section>
      </div>
    </AppLayout>
  );
};

export const MulaiPage: FC<{ ctx: PageCtx; partial: boolean; access: Access }> = ({ ctx, partial, access }) => (
  <TopLayout title="Selamat datang" ctx={ctx} sub="Setup awal">
    <div>
      <h1>Selamat datang di BackupBro</h1>
      <p class="lead">Akun admin sudah dibuat. Apa yang ingin Anda lakukan di VM ini?</p>
    </div>
    {partial ? (
      <Banner tone="info" action={<a class="btn" href="/">Buka Beranda</a>}>
        Setup sebelumnya belum selesai. Anda bisa melanjutkan dari wizard atau membuka Beranda.
      </Banner>
    ) : null}
    <div class="row">
      <a href="/wizard" class="big-choice primary">
        <span class="big-choice-title">Mulai backup baru</span>
        <span class="big-choice-desc">Untuk VM yang belum pernah dibackup dengan BackupBro. Anda memilih tempat penyimpanan, data yang dibackup, jadwal, lalu menyimpan Recovery Kit.</span>
        <span class="big-choice-cta">Sekitar 15 menit · Mulai</span>
      </a>
      <a href="/pulihkan-vm" class="big-choice">
        <span class="big-choice-title">Pulihkan dari backup yang sudah ada</span>
        <span class="big-choice-desc">Untuk VM baru yang menggantikan VM yang rusak, terkunci, atau terkena ransomware. Siapkan Recovery Kit yang Anda simpan saat setup dulu.</span>
        <span class="big-choice-cta">Butuh Recovery Kit · Pulihkan</span>
      </a>
    </div>
    <div class="row">
      <div class="note col-half">
        <strong>{describeAccess(access).title}</strong> {describeAccess(access).body}
      </div>
      <div class="note col-half">BackupBro disediakan apa adanya. Pilihan storage, jadwal backup, dan penyimpanan Recovery Kit menjadi tanggung jawab Anda sebagai pemilik VPS.</div>
    </div>
  </TopLayout>
);
