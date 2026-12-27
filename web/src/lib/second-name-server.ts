// The second name server's line on Server health
// (GET /api/v1/second-name-server).

export type SecondNameServer = {
  enabled: boolean;
  status?: {
    address: string;
    state: "in_step" | "behind" | "no_answer";
    zones: number;
    behind: string[];
    listed: boolean;
    checked_at: string;
  };
};

export function validSecondNameServer(v: unknown): v is SecondNameServer {
  if (typeof v !== "object" || v === null) return false;
  const { enabled, status } = v as { enabled?: unknown; status?: Record<string, unknown> };
  if (enabled === false) return status === undefined;
  return enabled === true && typeof status === "object" && status !== null &&
    typeof status.address === "string" && ["in_step", "behind", "no_answer"].includes(String(status.state)) &&
    typeof status.zones === "number" && typeof status.listed === "boolean" && typeof status.checked_at === "string" &&
    Array.isArray(status.behind) && status.behind.every((d) => typeof d === "string");
}

export type SecondWords = { tone: "success" | "warning" | "danger"; label: string; next: string };

export function secondWords(status: NonNullable<SecondNameServer["status"]>): SecondWords {
  if (status.state === "no_answer") {
    return { tone: "danger", label: "Does not answer", next: "Only this server answers for your domains. Check that the second server runs and that UDP and TCP port 53 reach it." };
  }
  if (status.state === "in_step") {
    const zones = status.zones === 1 ? "1 website's DNS zone" : `${status.zones} websites' DNS zones`;
    return { tone: "success", label: status.zones ? `In step on ${zones}` : "In step; no website's DNS is hosted here yet", next: "" };
  }
  if (status.behind.length === 0) {
    return { tone: "warning", label: "Has not received the list of zones", next: "Run nameserver.sh on the second server again, and check that it can reach TCP port 53 of this server." };
  }
  const count = status.behind.length === 1 ? "1 website" : `${status.behind.length} websites`;
  return { tone: "warning", label: `Behind on ${count}`, next: "A change takes up to a minute, or five after the second server was off. If this stays, run journalctl -u pdns on both servers and check that both clocks are synchronized." };
}
