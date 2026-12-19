export interface TestResult {
  results: { channel: string; ok: boolean; error: string }[];
}

const CHANNEL: Record<string, string> = { telegram: "Telegram", email: "Email", discord: "Discord", webhook: "Webhook", healthchecks: "Dead man's switch" };

export function describeTest(r: TestResult): { text: string; ok: boolean } {
  if (!r.results.length) return { text: "Belum ada kanal notifikasi yang aktif.", ok: false };
  const ok = r.results.filter((x) => x.ok).map((x) => CHANNEL[x.channel] ?? x.channel);
  const bad = r.results.filter((x) => !x.ok).map((x) => `${CHANNEL[x.channel] ?? x.channel} gagal${x.error ? ` (${x.error})` : ""}`);
  const parts = [];
  if (ok.length) parts.push(`Terkirim ke ${ok.join(", ")}.`);
  if (bad.length) parts.push(`${bad.join("; ")}.`);
  return { text: parts.join(" "), ok: bad.length === 0 };
}

