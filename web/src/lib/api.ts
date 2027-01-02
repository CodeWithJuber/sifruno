import { useEffect, useState } from "react";

export interface TrailItem {
  id: string;
  reason: string;
  actor: string;
  parent?: string;
  created: string;
  state: string;
  files: number;
}
export interface TrailReport {
  items: TrailItem[];
}
export interface BudgetReport {
  month: string;
  cap_usd_micros: number;
  reserved_usd_micros: number;
  spent_usd_micros: number;
  remaining_usd_micros: number;
  approval_required: boolean;
  over_cap?: boolean;
  reconciliation_required?: boolean;
}
export interface PlatformReport {
  os: string;
  arch: string;
  os_name: string;
  mode: string;
  control_plane_supported: boolean;
  hosting_runtime: string;
  compatibility_verified: boolean;
  profiles: {
    id: string;
    os: string;
    label: string;
    status: string;
    notes: string;
  }[];
}

interface Measurement {
  available: boolean;
  reason: string;
}
export interface ServerSample {
  sampled_at: string;
  cpu_usage_percent: number | null;
  memory_used_percent: number | null;
  storage_used_percent: number | null;
  network_rx_bytes_per_second: number | null;
  network_tx_bytes_per_second: number | null;
}
export interface ServerReport {
  sampled_at: string;
  os: string;
  arch: string;
  collector: {
    name: string;
    version: string;
    interval_seconds: number;
    history_limit: number;
    status: "available" | "partial" | "unavailable";
    reasons: string[];
  };
  cpu: Measurement & {
    usage_percent: number | null;
    logical_cores: number | null;
    physical_cores: number | null;
    model: string | null;
  };
  memory: Measurement & {
    total_bytes: number | null;
    used_bytes: number | null;
    available_bytes: number | null;
    used_percent: number | null;
  };
  storage: Measurement & {
    total_bytes: number | null;
    used_bytes: number | null;
    free_bytes: number | null;
    used_percent: number | null;
    disks: (Measurement & {
      id: string;
      label: string;
      total_bytes: number | null;
      used_bytes: number | null;
      free_bytes: number | null;
      used_percent: number | null;
    })[];
  };
  uptime: Measurement & { seconds: number | null };
  network: Measurement & {
    bytes_received: number | null;
    bytes_sent: number | null;
    rx_bytes_per_second: number | null;
    tx_bytes_per_second: number | null;
  };
  history: ServerSample[];
}
export interface ServiceItem {
  id: string;
  name: string;
  display_name: string;
  status: "running" | "stopped" | "paused" | "pending" | "unknown";
  start_type: "automatic" | "manual" | "disabled" | "unknown";
}
export interface ServicesReport {
  sampled_at: string;
  available: boolean;
  reason: string;
  manager: "windows-scm" | "systemd" | "unsupported";
  truncated: boolean;
  items: ServiceItem[];
}

type ObjectValue = Record<string, unknown>;
const isObject = (v: unknown): v is ObjectValue =>
  typeof v === "object" && v !== null && !Array.isArray(v);
const strings = (v: ObjectValue, keys: string[]) =>
  keys.every((k) => typeof v[k] === "string");
const money = (v: ObjectValue, keys: string[]) =>
  keys.every((k) => Number.isSafeInteger(v[k]) && (v[k] as number) >= 0);

export function validTrail(v: unknown): v is TrailReport {
  return (
    isObject(v) &&
    Array.isArray(v.items) &&
    v.items.every(
      (e) =>
        isObject(e) &&
        strings(e, ["id", "reason", "actor", "created", "state"]) &&
        (e.parent === undefined || typeof e.parent === "string") &&
        money(e, ["files"]),
    )
  );
}
export function validBudget(v: unknown): v is BudgetReport {
  return (
    isObject(v) &&
    strings(v, ["month"]) &&
    money(v, [
      "cap_usd_micros",
      "reserved_usd_micros",
      "spent_usd_micros",
      "remaining_usd_micros",
    ]) &&
    typeof v.approval_required === "boolean" &&
    (v.over_cap === undefined || typeof v.over_cap === "boolean") &&
    (v.reconciliation_required === undefined || typeof v.reconciliation_required === "boolean")
  );
}
export function validPlatform(v: unknown): v is PlatformReport {
  return (
    isObject(v) &&
    strings(v, ["os", "arch", "os_name", "mode", "hosting_runtime"]) &&
    typeof v.control_plane_supported === "boolean" &&
    typeof v.compatibility_verified === "boolean" &&
    Array.isArray(v.profiles) &&
    v.profiles.every(
      (p) =>
        isObject(p) && strings(p, ["id", "os", "label", "status", "notes"]),
    )
  );
}

const timestamp = (v: unknown) => typeof v === "string" && Number.isFinite(Date.parse(v));
const nullableNumber = (v: unknown, maximum = Infinity) =>
  v === null || (typeof v === "number" && Number.isFinite(v) && v >= 0 && v <= maximum);
const numbers = (v: ObjectValue, keys: string[], maximum = Infinity) =>
  keys.every((k) => nullableNumber(v[k], maximum));
const measurement = (v: unknown): v is ObjectValue =>
  isObject(v) && typeof v.available === "boolean" && typeof v.reason === "string";
const byteKeys = ["total_bytes", "used_bytes"];
export function validServer(v: unknown): v is ServerReport {
  if (!isObject(v) || !timestamp(v.sampled_at) || !strings(v, ["os", "arch"])) return false;
  const c = v.collector;
  if (!isObject(c) || !strings(c, ["name", "version"]) ||
      !money(c, ["interval_seconds", "history_limit"]) ||
      !["available", "partial", "unavailable"].includes(String(c.status)) ||
      !Array.isArray(c.reasons) || !c.reasons.every((r) => typeof r === "string")) return false;
  if (!measurement(v.cpu) || !nullableNumber(v.cpu.usage_percent, 100) ||
      !numbers(v.cpu, ["logical_cores", "physical_cores"]) ||
      !(v.cpu.model === null || typeof v.cpu.model === "string")) return false;
  if (!measurement(v.memory) || !numbers(v.memory, [...byteKeys, "available_bytes"]) ||
      !nullableNumber(v.memory.used_percent, 100)) return false;
  if (!measurement(v.storage) || !numbers(v.storage, [...byteKeys, "free_bytes"]) ||
      !nullableNumber(v.storage.used_percent, 100) || !Array.isArray(v.storage.disks) ||
      !v.storage.disks.every((d) => measurement(d) && strings(d, ["id", "label"]) &&
        numbers(d, [...byteKeys, "free_bytes"]) && nullableNumber(d.used_percent, 100))) return false;
  if (!measurement(v.uptime) || !nullableNumber(v.uptime.seconds) ||
      !measurement(v.network) || !numbers(v.network, ["bytes_received", "bytes_sent", "rx_bytes_per_second", "tx_bytes_per_second"])) return false;
  return Array.isArray(v.history) && v.history.every((s) => isObject(s) && timestamp(s.sampled_at) &&
    numbers(s, ["cpu_usage_percent", "memory_used_percent", "storage_used_percent"], 100) &&
    numbers(s, ["network_rx_bytes_per_second", "network_tx_bytes_per_second"]));
}
export function validServices(v: unknown): v is ServicesReport {
  return isObject(v) && timestamp(v.sampled_at) && measurement(v) &&
    ["windows-scm", "systemd", "unsupported"].includes(String(v.manager)) &&
    typeof v.truncated === "boolean" && Array.isArray(v.items) && v.items.every((s) =>
      isObject(s) && strings(s, ["id", "name", "display_name"]) &&
      ["running", "stopped", "paused", "pending", "unknown"].includes(String(s.status)) &&
      ["automatic", "manual", "disabled", "unknown"].includes(String(s.start_type)));
}

// error is in the panel's words: what happened, why and what to do, so a
// screen shows it as it is. technical keeps the request and the browser's
// or server's own words for "Technical details".
export interface Resource<T> {
  data?: T;
  loading: boolean;
  error?: string;
  technical?: string;
  loadedAt?: Date;
}

// Why a reading failed: the request did not reach the server, no answer came
// within 10 seconds, the server answered with an HTTP error, or its answer
// was not one the panel can read.
export type ReadFailure =
  | { kind: "network"; detail: string }
  | { kind: "timeout" }
  | { kind: "status"; status: number }
  | { kind: "contract" };

export function readProblem(url: string, failure: ReadFailure): { error: string; technical: string } {
  const where = `GET ${url}`;
  switch (failure.kind) {
    case "network":
      return {
        error: "The panel could not reach the server. This computer may be offline, or Sifruno may have stopped. Check the connection, then try again.",
        technical: `${where}: ${failure.detail || "the request did not reach the server"}`,
      };
    case "timeout":
      return { error: "The server did not answer within 10 seconds. It may be busy. Try again in a moment.", technical: `${where}: no answer within 10 s` };
    case "contract":
      return {
        error: "The server's answer was not in the form the panel expects. Reload the page; if it happens again, the panel and the server may be different versions.",
        technical: `${where}: the answer did not match the data contract`,
      };
    case "status": {
      const technical = `${where}: HTTP ${failure.status}`;
      if (failure.status === 401) return { error: "Your sign-in has ended. Sign in again to see this page.", technical };
      if (failure.status === 403) return { error: "The server refused this request. Reload the page, and sign in again if asked.", technical };
      return { error: `The server answered with an error (HTTP ${failure.status}). Try again in a moment; if it keeps failing, check that the Sifruno service is running.`, technical };
    }
  }
}

// A thrown ReadFailure, so the one catch below can tell the kinds apart.
class ReadError extends Error {
  constructor(public failure: ReadFailure) { super(failure.kind); }
}

export function useResource<T>(
  url: string | null,
  validate: (data: unknown) => data is T,
  revision: number,
  pollMilliseconds = 0,
): Resource<T> {
  const [resource, setResource] = useState<Resource<T>>({ loading: true });
  useEffect(() => {
    if (!url) {
      setResource({ loading: false });
      return;
    }
    let live = true;
    let pending = false;
    let controller: AbortController | undefined;
    const read = async () => {
      if (pending) return;
      pending = true;
      const request = new AbortController();
      controller = request;
      let timedOut = false;
      const timeout = setTimeout(() => { timedOut = true; request.abort(); }, 10000);
      setResource((previous) => ({ ...previous, loading: true }));
      await fetch(url, {
      signal: request.signal,
      headers: { Accept: "application/json" },
      cache: "no-store",
    })
      .then(async (response) => {
        if (!response.ok) throw new ReadError({ kind: "status", status: response.status });
        const data: unknown = await response.json().catch(() => { throw new ReadError({ kind: "contract" }); });
        if (!validate(data)) throw new ReadError({ kind: "contract" });
        if (live && !request.signal.aborted)
          setResource({ data, loading: false, loadedAt: new Date() });
      })
      .catch((error: unknown) => {
        if (!live || (request.signal.aborted && !timedOut)) return;
        // fetch rejects only when the request did not get through; its own
        // words ("Failed to fetch") go under Technical details.
        const failure: ReadFailure = timedOut ? { kind: "timeout" }
          : error instanceof ReadError ? error.failure
          : { kind: "network", detail: error instanceof Error ? `${error.name}: ${error.message}` : "" };
        setResource((previous) => ({ ...previous, loading: false, ...readProblem(url, failure) }));
      })
      .finally(() => { clearTimeout(timeout); pending = false; });
    };
    void read();
    const interval = pollMilliseconds ? setInterval(() => void read(), pollMilliseconds) : undefined;
    return () => {
      live = false;
      clearInterval(interval);
      controller?.abort();
    };
  }, [url, validate, revision, pollMilliseconds]);
  return resource;
}

export const usd = (micros: number) =>
  new Intl.NumberFormat("en-US", {
    style: "currency",
    currency: "USD",
    maximumFractionDigits: 2,
  }).format(micros / 1000000);
export function dateLabel(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime())
    ? "Date unavailable"
    : (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(globalThis.panelLocale, {
        dateStyle: "medium",
        timeStyle: "short",
      }).format(date));
}
