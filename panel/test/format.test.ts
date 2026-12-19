import { describe, expect, test } from "bun:test";
import { fmtAgo, fmtBytes, fmtDate, fmtDateTime, fmtDateTimeInline, fmtDay, fmtDuration, restoreFolderName, weekdayOfDate } from "../src/format";

const TZ = "Asia/Jakarta";
// Tuesday 15 Dec 2026, 09:00 in Jakarta (the designs' "today").
const NOW = new Date("2026-12-15T02:00:00Z");

describe("fmtBytes", () => {
  test("binary units with Indonesian decimal comma", () => {
    expect(fmtBytes(19756849561)).toBe("18,4 GB");
    expect(fmtBytes(88080384)).toBe("84 MB");
    expect(fmtBytes(327155712)).toBe("312 MB");
    expect(fmtBytes(2254857830)).toBe("2,1 GB");
    expect(fmtBytes(4096)).toBe("4 KB");
    expect(fmtBytes(4000)).toBe("3,9 KB");
    expect(fmtBytes(512)).toBe("512 B");
    expect(fmtBytes(0)).toBe("0 B");
    expect(fmtBytes(250 * 1024 ** 3)).toBe("250 GB");
    expect(fmtBytes(1.5 * 1024 ** 4)).toBe("1,5 TB");
    expect(fmtBytes(null)).toBe("–");
  });
});

describe("dates", () => {
  test("today / yesterday / weekday + date", () => {
    expect(fmtDateTime("2026-12-14T23:00:00Z", TZ, NOW)).toBe("Hari ini, 06:00");
    expect(fmtDateTime("2026-12-14T09:42:00Z", TZ, NOW)).toBe("Kemarin, 16:42");
    expect(fmtDateTime("2026-12-12T19:00:00Z", TZ, NOW)).toBe("Min 13 Des, 02:00");
    expect(fmtDateTime("2026-12-15T05:00:00Z", TZ, NOW)).toBe("Hari ini, 12:00");
    expect(fmtDateTime("2026-12-15T19:00:00Z", TZ, NOW)).toBe("Besok, 02:00");
  });

  test("day boundary follows the engine timezone, not UTC", () => {
    // 18:00 UTC on 14 Dec is 01:00 on 15 Dec in Jakarta.
    expect(fmtDay("2026-12-14T18:00:00Z", TZ, NOW)).toBe("Hari ini");
    expect(fmtDay("2026-12-14T18:00:00Z", "UTC", NOW)).toBe("Kemarin");
  });

  test("other years include the year", () => {
    expect(fmtDateTime("2025-12-13T19:00:00Z", TZ, NOW)).toBe("14 Des 2025, 02:00");
  });

  test("relative ages", () => {
    expect(fmtAgo("2026-12-15T01:59:40Z", TZ, NOW)).toBe("Baru saja");
    expect(fmtAgo("2026-12-15T01:30:00Z", TZ, NOW)).toBe("30 menit lalu");
    expect(fmtAgo("2026-12-14T23:00:00Z", TZ, NOW)).toBe("3 jam lalu");
    expect(fmtAgo("2026-12-14T03:00:00Z", TZ, NOW)).toBe("Kemarin");
    expect(fmtAgo("2026-12-13T03:00:00Z", TZ, NOW)).toBe("2 hari lalu");
    expect(fmtAgo("2026-09-14T02:00:00Z", TZ, NOW)).toBe("3 bulan lalu");
  });

  test("inline form for sentences", () => {
    expect(fmtDateTimeInline("2026-12-14T23:01:00Z", TZ, NOW)).toBe("hari ini pukul 06:01");
    expect(fmtDateTimeInline("2026-12-12T19:00:00Z", TZ, NOW)).toBe("Min 13 Des pukul 02:00");
  });

  test("plain dates and helpers", () => {
    expect(fmtDate("2026-12-15T02:00:00Z", TZ)).toBe("15 Des 2026");
    expect(weekdayOfDate("2026-12-14")).toBe("Sen");
    expect(weekdayOfDate("2026-12-14", true)).toBe("Senin");
    expect(restoreFolderName(NOW, TZ)).toBe("pulihkan-15des");
    expect(fmtDateTime(null, TZ)).toBe("–");
    expect(fmtDateTime("bukan tanggal", TZ)).toBe("–");
  });

  test("unknown timezone falls back instead of throwing", () => {
    expect(fmtDateTime("2026-12-15T02:00:00Z", "Mars/Olympus", NOW)).toBe("Hari ini, 02:00");
  });
});

describe("fmtDuration", () => {
  test("seconds, minutes, hours", () => {
    expect(fmtDuration(48000)).toBe("48 detik");
    expect(fmtDuration(125000)).toBe("2 menit 5 detik");
    expect(fmtDuration(120000)).toBe("2 menit");
    expect(fmtDuration(3780000)).toBe("1 jam 3 menit");
  });
});
