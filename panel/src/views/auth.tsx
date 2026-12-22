import type { FC } from "hono/jsx";
import { logCommand } from "../runtime";
import { AppLayout, Csrf, TopLayout, type PageCtx } from "./ui";

export const LoginPage: FC<{ ctx: PageCtx; next: string; error?: string; username?: string }> = ({ ctx, next, error, username }) => (
  <TopLayout title="Masuk" ctx={ctx} narrow>
    <div>
      <h1>Masuk ke BackupBro</h1>
      <p class="lead">{ctx.hostname ? `Panel backup untuk ${ctx.hostname}.` : "Panel backup VPS Anda."}</p>
    </div>
    <form method="post" action="/login" class="card stack" novalidate>
      <Csrf ctx={ctx} />
      <input type="hidden" name="next" value={next} />
      {error ? (
        <div class="form-error" role="alert" id="login-err">
          {error}
        </div>
      ) : null}
      <div class="field">
        <label for="username">Nama pengguna</label>
        <input class="input" id="username" name="username" autocomplete="username" required value={username ?? ""} autofocus={!username} aria-describedby={error ? "login-err" : undefined} />
      </div>
      <div class="field">
        <label for="password">Password</label>
        <input class="input" id="password" name="password" type="password" autocomplete="current-password" required autofocus={!!username} />
      </div>
      <button type="submit" class="btn btn-primary">
        Masuk
      </button>
    </form>
    <p class="note">Dikunci 15 menit setelah 5 kali salah password. Lupa password? Hapus file panel.db di folder data lalu buat akun baru dengan kode setup dari log BackupBro ({logCommand(ctx.runtime)}). Backup Anda tidak ikut terhapus.</p>
  </TopLayout>
);

export const SetupPage: FC<{ ctx: PageCtx; error?: string; username?: string }> = ({ ctx, error, username }) => (
  <TopLayout title="Setup awal" ctx={ctx} sub="Setup awal" narrow>
    <div>
      <h1>Buat akun admin</h1>
      <p class="lead">Akun ini dipakai untuk membuka panel. Kode setup ada di log BackupBro ({logCommand(ctx.runtime)}) dan di file setup.token di folder data BackupBro.</p>
    </div>
    <form method="post" action="/setup" class="card stack" novalidate>
      <Csrf ctx={ctx} />
      {error ? (
        <div class="form-error" role="alert">
          {error}
        </div>
      ) : null}
      <div class="field">
        <label for="code">Kode setup</label>
        <input class="input mono" id="code" name="code" required autocomplete="one-time-code" autocapitalize="characters" spellcheck={false} placeholder="XXXX-XXXX-XXXX-XXXX" aria-describedby="code-h" autofocus />
        <div class="hint" id="code-h">
          Jalankan <span class="mono">docker logs backupbro</span> di VPS untuk melihatnya.
        </div>
      </div>
      <div class="field">
        <label for="username">Nama pengguna</label>
        <input class="input" id="username" name="username" required autocomplete="username" value={username ?? "admin"} />
      </div>
      <div class="field">
        <label for="password">Password</label>
        <input class="input" id="password" name="password" type="password" required minlength={12} autocomplete="new-password" aria-describedby="password-h" />
        <div class="hint" id="password-h">
          Minimal 12 karakter. Simpan di password manager.
        </div>
      </div>
      <div class="field">
        <label for="confirm">Ulangi password</label>
        <input class="input" id="confirm" name="confirm" type="password" required minlength={12} autocomplete="new-password" />
      </div>
      <button type="submit" class="btn btn-primary">
        Buat akun dan lanjut
      </button>
    </form>
  </TopLayout>
);

export const ErrorPage: FC<{ ctx: PageCtx; title: string; message: string; withNav?: boolean; retry?: boolean }> = ({ ctx, title, message, withNav, retry }) => {
  const body = (
    <>
      <h1>{title}</h1>
      <div class="banner banner-danger" role="alert">
        <div class="banner-text">{message}</div>
        {retry ? (
          <a class="btn btn-danger" href={ctx.path}>
            Muat ulang
          </a>
        ) : null}
      </div>
      <div>
        <a href="/" class="strong">
          Kembali ke Beranda
        </a>
      </div>
    </>
  );
  return withNav ? (
    <AppLayout title={title} ctx={ctx}>
      {body}
    </AppLayout>
  ) : (
    <TopLayout title={title} ctx={ctx} narrow>
      {body}
    </TopLayout>
  );
};
