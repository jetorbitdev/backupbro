import { describe, expect, test } from "bun:test";
import { loadRuntime, logCommand, unreachableMessage } from "../src/runtime";
import { DestConnect, JobSources } from "../src/views/forms";

describe("runtime", () => {
  test("defaults to the Docker container", () => {
    expect(loadRuntime({})).toEqual({ kind: "docker", hostRoot: "/host" });
    expect(loadRuntime({ BB_HOST_ROOT: "/host/" })).toEqual({ kind: "docker", hostRoot: "/host" });
  });

  test("native install sees the host at /", () => {
    const r = loadRuntime({ BB_RUNTIME: "native" });
    expect(r).toEqual({ kind: "native", hostRoot: "/" });
    expect(logCommand(r)).toBe("journalctl -u backupbro");
    expect(unreachableMessage(r)).toContain("journalctl -u backupbro");
    expect(unreachableMessage(r)).not.toContain("docker");
  });

  test("local destination asks for a host path in native mode", () => {
    const native = String(DestConnect({ runtime: { kind: "native", hostRoot: "/" } }));
    expect(native).toContain('placeholder="/mnt/disk2/backup"');
    expect(native).not.toContain("/host/");
    const docker = String(DestConnect({ runtime: { kind: "docker", hostRoot: "/host" } }));
    expect(docker).toContain('placeholder="/host/mnt/disk2/backup"');
  });

  test("hooks say where they run", () => {
    expect(String(JobSources({ runtime: { kind: "native", hostRoot: "/" }, withTemplates: false }))).toContain("di server ini sebagai root");
    expect(String(JobSources({ runtime: { kind: "docker", hostRoot: "/host" }, withTemplates: false }))).toContain("di container BackupBro");
  });
});
