// Shapes from docs/ENGINE-API.md. Shared by server views, client scripts and the dev mock.

export interface Health {
  ok: boolean;
  version: string;
  resticVersion: string;
  hostname: string;
  os: string;
  time: string;
  timezone: string;
}

export interface EngineState {
  configured: boolean;
  destinations: number;
  jobs: number;
  recoveryKitConfirmedAt: string | null;
}

export interface Settings {
  hostname: string;
  timezone: string;
  limitUploadKiB: number;
  limitDownloadKiB: number;
  verify: { checkCron: string; checkSubsetPercent: number; restoreTestCron: string };
}

export type DestType = "s3" | "sftp" | "ftp" | "rest" | "local" | "gdrive";

export interface DestCheck {
  at: string;
  ok: boolean;
  canWrite: boolean;
  canRead: boolean;
  canDelete: boolean;
  objectLock: { enabled: boolean; mode: string; days: number } | null;
  appendOnly: boolean;
  immutable: boolean;
  repoInitialized: boolean;
  messages: string[];
  error: string;
}

export interface Destination {
  id: string;
  name: string;
  type: DestType;
  config: Record<string, unknown>;
  secretsSet: string[];
  repoPasswordSet: boolean;
  repository: string;
  createdAt: string;
  check: DestCheck | null;
  stats: { bytes: number; snapshots: number; at: string } | null;
  usedBy: string[];
}

export interface Schedule {
  cron: string;
  label: string;
}

export interface Retention {
  keepLast: number;
  keepHourly: number;
  keepDaily: number;
  keepWeekly: number;
  keepMonthly: number;
  label: string;
}

export interface SshTarget {
  host: string;
  port: number;
  user: string;
}

export interface DatabaseSource {
  name: string;
  type: "mysql" | "postgres" | "mongo" | "sqlite";
  host?: string;
  port?: number;
  user?: string;
  database?: string;
  path?: string;
  ssh?: SshTarget | null;
  secretsSet?: string[];
}

export interface RemoteSource {
  name: string;
  host: string;
  port: number;
  user: string;
  paths: string[];
  secretsSet?: string[];
}

export interface RunRef {
  runId: string;
  status: RunStatus;
  at: string;
  durationMs: number;
  /** null/absent on runs recorded by older engines */
  warnings?: string[] | null;
}

export interface Job {
  id: string;
  name: string;
  template: string;
  description: string;
  enabled: boolean;
  schedule: Schedule;
  retention: Retention;
  sources: { paths: string[]; excludes: string[]; remote: RemoteSource[]; databases: DatabaseSource[] };
  hooks: { before: string; after: string };
  destinationId: string;
  copyDestinationIds: string[];
  createdAt: string;
  last: RunRef | null;
  next: string | null;
}

export type JobSummary = Omit<Job, "sources" | "hooks"> & { sourcesLabel: string };

export interface Template {
  key: string;
  label: string;
  description: string;
  available: boolean;
}

export interface Discover {
  wordpress: { path: string; dbName: string; dbUser: string; dbHost: string }[];
  dockerVolumes: { name: string; path: string; bytes: number }[];
  configPaths: string[];
  sqlite: string[];
}

export type RunStatus = "queued" | "running" | "success" | "failed" | "partial";

export interface Run {
  id: string;
  jobId: string;
  jobName: string;
  trigger: "schedule" | "manual";
  status: RunStatus;
  startedAt: string;
  finishedAt: string | null;
  durationMs: number;
  bytesAdded: number;
  filesNew: number;
  filesChanged: number;
  snapshots: { id: string; kind: string; label: string }[];
  copies: { destinationId: string; status: string; error: string }[];
  error: string;
  /** null/absent on runs recorded by older engines */
  warnings?: string[] | null;
  log?: string;
}

export interface PointItem {
  snapshotId: string;
  kind: "files" | "remote" | "db" | "config";
  label: string;
  dbType?: string;
  dbName?: string;
  path?: string;
  paths?: string[];
  bytes: number;
}

export interface Point {
  runId: string;
  time: string;
  trigger: "schedule" | "manual";
  bytesAdded: number;
  totalBytes: number;
  note: string;
  items: PointItem[];
}

export interface PointsResponse {
  destinationId: string;
  total: number;
  points: Point[];
}

export interface LsEntry {
  name: string;
  path: string;
  type: "dir" | "file" | "symlink";
  size: number;
  mtime: string;
}

export interface Task {
  id: string;
  kind: "restore" | "verify" | "restore-test" | "recover";
  status: "running" | "success" | "failed";
  startedAt: string;
  finishedAt: string | null;
  progress: number;
  message: string;
  log: string;
  error: string;
}

export interface RecoveryKit {
  destinationId: string;
  repository: string;
  storageLabel: string;
  repoPassword: string;
  createdAt: string;
  hostname: string;
  includesCredentials: boolean;
  text: string;
  filename: string;
}

export interface NotifyChannel {
  enabled: boolean;
  mode: "all" | "failures";
  secretsSet: string[];
}

export interface Notifications {
  telegram: NotifyChannel & { chatId: string };
  email: NotifyChannel & {
    smtpHost: string;
    smtpPort: number;
    smtpUser: string;
    from: string;
    to: string;
    tls: string;
  };
  discord: NotifyChannel;
  webhook: NotifyChannel & { url: string };
  healthchecks: { enabled: boolean; url: string; graceHours: number; lastPingAt: string | null; lastPingOk: boolean | null };
  events: { storageLow: boolean; restoreTest: boolean };
}

export type ProtectionState = "ok" | "warning" | "danger" | "unconfigured";

export interface Overview {
  host: { hostname: string; os: string };
  protection: { state: ProtectionState; title: string; message: string; immutable: boolean };
  lastRun: { id: string; jobId: string; jobName: string; status: RunStatus; startedAt: string; finishedAt: string | null; durationMs: number } | null;
  nextRun: { jobId: string; jobName: string; at: string; activeJobs: number } | null;
  restorePoints: { count: number; jobs: number; bytes: number };
  primaryDestination: { id: string; name: string; detail: string } | null;
  history: {
    days: { date: string; success: number; failed: number }[];
    success: number;
    failed: number;
    lastFailure: { runId: string; jobName: string; at: string; error: string; recovered: boolean } | null;
  };
  rule32110: { score: number; max: number; items: { key: string; ok: boolean; label: string; detail: string }[] };
  recoveryKit: { confirmedAt: string | null; daysAgo: number | null; due: boolean };
  notifications: { key: string; label: string; enabled: boolean; detail: string; lastPingAt?: string | null }[];
  jobs: JobSummary[];
}
