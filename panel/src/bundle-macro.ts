// Runs at build time (imported `with { type: "macro" }`), so client scripts end up
// as string constants inside the compiled binary. Bun.build cannot be called from a
// macro while bundling, hence the CLI subprocess.
export function bundleClient(entry: string): string {
  const path = new URL(entry, import.meta.url).pathname;
  const r = Bun.spawnSync(
    [process.execPath, "build", path, "--target=browser", "--format=iife", "--minify"],
    { stdout: "pipe", stderr: "pipe", env: { ...process.env, BUN_BE_BUN: "1" } },
  );
  if (r.exitCode !== 0) throw new Error(`bundle ${entry} gagal:\n${r.stderr.toString()}`);
  return r.stdout.toString();
}
