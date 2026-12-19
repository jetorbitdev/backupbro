import type { Access } from "./config";

export interface AccessSummary {
  /** true when the panel is not reachable from the public internet without TLS */
  safe: boolean;
  line: string;
  title: string;
  body: string;
}

export function describeAccess(a: Access): AccessSummary {
  const where = a.url ?? a.listen;
  switch (a.mode) {
    case "local":
      return {
        safe: true,
        line: `Hanya mendengarkan di ${a.listen}`,
        title: "Panel ini tidak terbuka ke internet.",
        body: `BackupBro hanya bisa dibuka dari komputer Anda lewat SSH tunnel ke ${a.listen}. Butuh akses tanpa tunnel? Jalankan ulang installer dan pilih domain HTTPS atau IP privat.`,
      };
    case "domain":
      return {
        safe: true,
        line: `Dibuka lewat ${where} (HTTPS dari Caddy); panel sendiri hanya mendengarkan di ${a.listen}`,
        title: `Panel ini terbuka di ${where}.`,
        body: "Sertifikat HTTPS diurus otomatis oleh Caddy. Pakai password admin yang panjang dan unik, karena halaman login bisa dijangkau siapa pun.",
      };
    case "private":
      return {
        safe: true,
        line: `Mendengarkan di ${a.listen} (jaringan privat)`,
        title: "Panel ini hanya terbuka di jaringan privat.",
        body: `Perangkat yang terhubung ke jaringan privat yang sama (misalnya Tailscale atau WireGuard) bisa membuka ${where}. Pastikan port ini tidak terbuka di IP publik.`,
      };
    case "public":
      return {
        safe: false,
        line: `Terbuka di IP publik ${where} dengan HTTPS self-signed`,
        title: `Panel ini terbuka di internet (${where}).`,
        body: "Koneksinya terenkripsi dengan sertifikat self-signed, jadi browser menampilkan peringatan. Cocokkan sidik jari sertifikat dari installer sebelum menerimanya. Domain HTTPS atau IP privat lebih aman; batasi port ini dengan firewall bila bisa.",
      };
  }
}
