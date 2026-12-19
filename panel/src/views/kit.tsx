import type { FC } from "hono/jsx";
import type { RecoveryKit } from "../types";
import { fmtDate } from "../format";
import { Csrf, TopLayout, type PageCtx } from "./ui";

/** Shown when a kit download/print needs the admin password (no-JS friendly). */
export const KitPasswordPage: FC<{ ctx: PageCtx; action: string; error?: string; includeCredentials: boolean; destinationId: string }> = (p) => (
  <TopLayout title="Konfirmasi password" ctx={p.ctx} narrow exit={{ href: "/keamanan", label: "Kembali" }}>
    <div>
      <h1>Masukkan password admin</h1>
      <p class="lead">Recovery Kit berisi password backup. Masukkan ulang password admin untuk membukanya.</p>
    </div>
    <form method="post" action={p.action} class="card stack">
      <Csrf ctx={p.ctx} />
      <input type="hidden" name="includeCredentials" value={String(p.includeCredentials)} />
      <input type="hidden" name="destinationId" value={p.destinationId} />
      {p.error ? (
        <div class="form-error" role="alert">
          {p.error}
        </div>
      ) : null}
      <div class="field">
        <label for="kit-pass">Password admin</label>
        <input class="input" id="kit-pass" name="password" type="password" autocomplete="current-password" required autofocus />
      </div>
      <button type="submit" class="btn btn-primary">
        Buka Recovery Kit
      </button>
    </form>
  </TopLayout>
);

export const KitPrintPage: FC<{ ctx: PageCtx; kit: RecoveryKit }> = ({ ctx, kit }) => (
  <TopLayout title="Recovery Kit" ctx={ctx} script="print" narrow>
    <div class="print-page stack">
      <div class="row-between no-print">
        <p class="small muted">Pilih "Simpan sebagai PDF" di dialog cetak untuk menyimpan file PDF.</p>
        <button type="button" class="btn btn-primary" id="print-btn">
          Cetak / simpan PDF
        </button>
      </div>
      <h1>BackupBro Recovery Kit</h1>
      <dl class="kv">
        <div>
          <dt>Alamat backup</dt>
          <dd class="mono">{kit.repository}</dd>
        </div>
        <div>
          <dt>Jenis storage</dt>
          <dd>{kit.storageLabel}</dd>
        </div>
        <div>
          <dt>Password backup</dt>
          <dd class="mono">{kit.repoPassword}</dd>
        </div>
        <div>
          <dt>Dibuat</dt>
          <dd>
            {fmtDate(kit.createdAt, ctx.tz)} dari {kit.hostname}
          </dd>
        </div>
        <div>
          <dt>Kredensial storage</dt>
          <dd>{kit.includesCredentials ? "Disertakan. Simpan file ini serahasia password." : "Tidak disertakan. Buat key baru di provider storage saat restore."}</dd>
        </div>
      </dl>
      <p class="small">Langkah restore: buat VM baru, pasang BackupBro, pilih "Pulihkan dari backup yang sudah ada", lalu tempel seluruh isi di bawah ini.</p>
      <pre class="note">{kit.text}</pre>
    </div>
  </TopLayout>
);
