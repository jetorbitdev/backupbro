import { $, $$, api, boot, busy, errorMessage, postForm, readJson, setStatus, tz, ApiError } from "./lib";
import { mountConnect, mountPicker, NEXT_LABEL, S3_PRESETS } from "./destform";
import { mountSchedule, mountSources } from "./jobform";
import { showStep } from "./steps";
import { fmtDate } from "../format";
import type { Destination, Discover, Notifications, RecoveryKit, Template } from "../types";

interface Data {
  templates: Template[];
  discover: Discover;
  destinations: Destination[];
  notifications: Notifications | null;
  hostname: string;
}

interface State {
  destinationId?: string;
  jobId?: string;
  destName?: string;
}

const KEY = "bb-wizard";
const load = (): State => {
  try {
    return JSON.parse(sessionStorage.getItem(KEY) || "{}") as State;
  } catch {
    return {};
  }
};
const store = (s: State) => sessionStorage.setItem(KEY, JSON.stringify(s));
const v = (id: string) => (document.getElementById(id) as HTMLInputElement | HTMLSelectElement | null)?.value.trim() ?? "";

boot(() => {
  const data = readJson<Data | null>("page-data", null);
  if (!data) return;
  const state = load();
  let destinations = data.destinations;

  // ---- step 1 + 2: destination ----
  const conn = mountConnect($("#dest-connect")!, { hostname: data.hostname });
  const next0 = $<HTMLButtonElement>('section[data-step="0"] [data-next]')!;
  const picker = mountPicker($("#dest-type-picker")!, (k) => (next0.textContent = NEXT_LABEL[k]));
  next0.addEventListener("click", () => {
    conn.setKind(picker.kind());
    showStep(1);
  });
  const saveDest = $<HTMLButtonElement>("#d-save")!;
  conn.onTested((c) => (saveDest.disabled = !c));

  // ---- step 3: sources ----
  const sources = mountSources($("#job-sources")!, { templates: data.templates, discover: data.discover, template: data.discover.wordpress.length ? "wordpress" : "files", withTemplates: true });

  // ---- step 4: schedule ----
  const schedule = mountSchedule($("#job-schedule")!, { destinations, primaryId: state.destinationId ?? "", defaults: { freq: "daily", ret: "d30" } });

  saveDest.addEventListener("click", () =>
    busy(saveDest, "Menyimpan dan menyiapkan repository…", async () => {
      const d = await conn.save(state.destinationId);
      if (!d) return;
      state.destinationId = d.id;
      state.destName = d.name;
      store(state);
      destinations = [...destinations.filter((x) => x.id !== d.id), d];
      schedule.setDestinations(destinations, d.id);
      showStep(2);
    }),
  );

  $("#src-next")?.addEventListener("click", () => {
    const src = sources.collect();
    const out = $("#job-save-status");
    if (typeof src === "string") {
      // show the message near the button the user pressed
      const msg = document.createElement("div");
      msg.className = "form-error";
      msg.setAttribute("role", "alert");
      msg.textContent = src;
      const box = $('section[data-step="2"] .footer-nav')!;
      box.querySelector(".form-error")?.remove();
      box.prepend(msg);
      return;
    }
    $('section[data-step="2"] .footer-nav .form-error')?.remove();
    setStatus(out, "");
    showStep(3);
  });

  const saveNotifications = async () => {
    const tgToken = v("qn-tg-token");
    const tgChat = v("qn-tg-chat");
    const smtpHost = v("qn-smtp-host");
    const to = v("qn-mail-to");
    if (!(tgToken && tgChat) && !(smtpHost && to)) return;
    const base = data.notifications ?? (await api<Notifications>("GET", "/api/notifications"));
    const mode = v("qn-mode") === "all" ? "all" : "failures";
    const body: Notifications & { secrets: Record<string, Record<string, string>> } = { ...base, secrets: {} };
    if (tgToken && tgChat) {
      body.telegram = { ...base.telegram, enabled: true, chatId: tgChat, mode };
      body.secrets.telegram = { botToken: tgToken };
    }
    if (smtpHost && to) {
      body.email = { ...base.email, enabled: true, smtpHost, smtpPort: Number(v("qn-smtp-port")) || 587, smtpUser: v("qn-smtp-user"), from: v("qn-smtp-user") || to, to, tls: base.email.tls || "starttls", mode };
      if (v("qn-smtp-pass")) body.secrets.email = { smtpPassword: v("qn-smtp-pass") };
    }
    await api("PUT", "/api/notifications", body);
  };

  const jobSave = $<HTMLButtonElement>("#job-save")!;
  jobSave.addEventListener("click", () => {
    const out = $("#job-save-status");
    const src = sources.collect();
    if (typeof src === "string") return setStatus(out, src, "err");
    const sch = schedule.collect();
    if (typeof sch === "string") return setStatus(out, sch, "err");
    const { secrets, ...rest } = src;
    const body = { ...rest, ...sch, secrets };
    void busy(jobSave, "Menyimpan…", async () => {
      try {
        if (state.jobId) await api("PUT", `/api/jobs/${encodeURIComponent(state.jobId)}`, body);
        else {
          const job = await api<{ id: string }>("POST", "/api/jobs", body, { "X-BB-Wizard": "1" });
          state.jobId = job.id;
          store(state);
        }
      } catch (err) {
        return setStatus(out, errorMessage(err), "err");
      }
      try {
        await saveNotifications();
      } catch (err) {
        setStatus(out, `Jadwal tersimpan, tetapi notifikasi gagal disimpan: ${errorMessage(err)}`, "err");
        await new Promise((r) => setTimeout(r, 2500));
      }
      showStep(4);
      void loadKit();
    });
  });

  for (const b of $$<HTMLButtonElement>("[data-back]")) {
    b.addEventListener("click", () => {
      const cur = Number(b.closest<HTMLElement>("section[data-step]")?.dataset.step ?? 1);
      showStep(Math.max(0, cur - 1));
    });
  }

  // ---- step 5: recovery kit ----
  let needPassword = false;
  let saved = false;
  const kitStatus = $("#kit-status");
  const creds = $<HTMLInputElement>("#kit-creds")!;
  const confirm = $<HTMLInputElement>("#kit-confirm")!;
  const finish = $<HTMLButtonElement>("#kit-finish")!;
  const hint = $("#kit-hint")!;

  const kitFields = () => ({ includeCredentials: String(creds.checked), destinationId: state.destinationId ?? "", password: needPassword ? v("kit-pass") : "" });

  const refreshFinish = () => {
    const ready = saved && confirm.checked;
    finish.disabled = !ready;
    hint.hidden = ready;
    hint.textContent = !saved && !confirm.checked ? "Unduh atau kirim Recovery Kit, lalu centang konfirmasi." : saved ? "Centang konfirmasi setelah file tersimpan." : "Unduh atau kirim Recovery Kit dulu.";
  };
  const markSaved = () => {
    saved = true;
    $("#kit-saved")!.hidden = false;
    refreshFinish();
  };
  confirm.addEventListener("change", refreshFinish);

  const dest = () => destinations.find((d) => d.id === state.destinationId);
  const credsLabel = () => {
    const d = dest();
    if (!d) return;
    const what =
      d.type === "s3"
        ? (() => {
            const p = Object.values(S3_PRESETS).find((x) => x.provider === d.config.provider && x.provider !== "other");
            return p ? `${p.keyLabel} dan ${p.secretLabel} ${p.label}` : "access key dan secret key";
          })()
        : d.type === "local"
          ? "tidak ada kredensial"
          : "user dan password atau key server";
    $("#kit-creds-what")!.textContent = what;
  };

  const loadKit = async () => {
    credsLabel();
    const dl = $("#kit-dl")!;
    dl.setAttribute("aria-busy", "true");
    try {
      const body = { includeCredentials: creds.checked, destinationId: state.destinationId ?? "", password: needPassword ? v("kit-pass") : "" };
      const kit = await api<RecoveryKit>("POST", "/api/recovery-kit", body);
      $("#kit-repo")!.textContent = kit.repository;
      $("#kit-storage")!.textContent = kit.storageLabel;
      $("#kit-pw")!.textContent = kit.repoPassword;
      $("#kit-created")!.textContent = `${fmtDate(kit.createdAt, tz())} dari ${kit.hostname}`;
      $("#kit-pass-box")!.hidden = true;
      setStatus(kitStatus, "");
    } catch (err) {
      if (err instanceof ApiError && (err.code === "password_required" || err.code === "wrong_password" || err.code === "locked")) {
        needPassword = true;
        $("#kit-pass-box")!.hidden = false;
        if (err.code !== "password_required") setStatus(kitStatus, err.message, "err");
        $<HTMLInputElement>("#kit-pass")?.focus();
      } else setStatus(kitStatus, errorMessage(err), "err");
    } finally {
      dl.setAttribute("aria-busy", "false");
    }
  };

  $("#kit-unlock")?.addEventListener("click", () => void loadKit());
  $<HTMLInputElement>("#kit-pass")?.addEventListener("keydown", (e) => {
    if (e.key === "Enter") void loadKit();
  });
  creds.addEventListener("change", () => void loadKit());

  $("#kit-pdf")?.addEventListener("click", () => {
    const f = kitFields();
    if (needPassword) postForm("/recovery-kit/print", f, "_blank");
    else window.open(`/recovery-kit/print?${new URLSearchParams({ includeCredentials: f.includeCredentials, destinationId: f.destinationId })}`, "_blank", "noopener");
    markSaved();
  });
  $("#kit-txt")?.addEventListener("click", () => {
    postForm("/api/recovery-kit/download.txt", kitFields());
    markSaved();
  });
  $<HTMLButtonElement>("#kit-email")?.addEventListener("click", (e) =>
    busy(e.currentTarget as HTMLButtonElement, "Mengirim…", async () => {
      try {
        const f = kitFields();
        await api("POST", "/api/recovery-kit/email", { includeCredentials: creds.checked, password: f.password });
        setStatus(kitStatus, "Recovery Kit terkirim ke email Anda.", "ok");
        markSaved();
      } catch (err) {
        setStatus(kitStatus, err instanceof ApiError && err.code === "smtp_not_configured" ? "Email belum diatur. Isi pengaturan email di langkah 4 atau di halaman Notifikasi." : errorMessage(err), "err");
      }
    }),
  );

  finish.addEventListener("click", () =>
    busy(finish, "Menyimpan…", async () => {
      try {
        await api("POST", "/api/recovery-kit/confirm", {});
        if (state.jobId) {
          await api("POST", `/api/jobs/${encodeURIComponent(state.jobId)}/run`).catch((err) => {
            if (!(err instanceof ApiError && err.code === "already_queued")) throw err;
          });
        }
        sessionStorage.removeItem(KEY);
        location.href = "/";
      } catch (err) {
        setStatus(kitStatus, errorMessage(err), "err");
      }
    }),
  );
  refreshFinish();

  // Resume after a reload: secrets are never kept in the browser, so jump to the first step that still needs input.
  if (state.destinationId && destinations.some((d) => d.id === state.destinationId)) {
    schedule.setDestinations(destinations, state.destinationId);
    if (state.jobId) {
      showStep(4);
      void loadKit();
    } else showStep(2);
  } else if (state.destinationId) {
    sessionStorage.removeItem(KEY);
  }
});
