/** How BackupBro was installed: in the Docker container, or directly on the host with systemd. */
export type RuntimeKind = "docker" | "native";

export interface Runtime {
  kind: RuntimeKind;
  /** Where the host filesystem is visible to the engine: /host in the container, / on the host. */
  hostRoot: string;
}

export const DOCKER_RUNTIME: Runtime = { kind: "docker", hostRoot: "/host" };

export function loadRuntime(env: Record<string, string | undefined>): Runtime {
  const kind: RuntimeKind = env.BB_RUNTIME === "native" ? "native" : "docker";
  const root = (env.BB_HOST_ROOT || (kind === "native" ? "/" : "/host")).replace(/\/+$/, "") || "/";
  return { kind, hostRoot: root };
}

export function logCommand(r: Runtime): string {
  return r.kind === "native" ? "journalctl -u backupbro" : "docker logs backupbro";
}

export function unreachableMessage(r: Runtime): string {
  const what = r.kind === "native" ? "service backupbro" : "container";
  return (
    `Engine BackupBro tidak bisa dihubungi. Biasanya ini terjadi saat ${what} baru dinyalakan ulang. ` +
    `Tunggu beberapa detik lalu muat ulang halaman. Kalau masih gagal, cek log dengan ${logCommand(r)}.`
  );
}

/** Path the engine sees for a host path, e.g. /mnt/disk2/backup → /host/mnt/disk2/backup in the container. */
export function enginePath(r: Runtime, hostPath: string): string {
  return r.hostRoot === "/" ? hostPath : r.hostRoot + hostPath;
}
