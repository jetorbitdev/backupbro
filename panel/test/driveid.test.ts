import { describe, expect, test } from "bun:test";
import { driveId } from "../src/client/destform";

describe("driveId", () => {
  test("ambil ID dari alamat Google Drive", () => {
    expect(driveId("https://drive.google.com/drive/folders/0AbCdEfGhIjKlUk9PVA")).toBe("0AbCdEfGhIjKlUk9PVA");
    expect(driveId("https://drive.google.com/drive/u/1/folders/1a2B3c4D5e6F7g8H9i?usp=sharing")).toBe("1a2B3c4D5e6F7g8H9i");
    expect(driveId("https://drive.google.com/open?id=1a2B3c4D5e6F7g8H9i")).toBe("1a2B3c4D5e6F7g8H9i");
  });
  test("ID polos dan kosong diterima apa adanya", () => {
    expect(driveId("0AbCdEfGhIjKlUk9PVA")).toBe("0AbCdEfGhIjKlUk9PVA");
    expect(driveId("")).toBe("");
  });
  test("teks lain ditolak", () => {
    expect(driveId("https://drive.google.com/drive/my-drive")).toBeNull();
    expect(driveId("folder saya")).toBeNull();
  });
});
