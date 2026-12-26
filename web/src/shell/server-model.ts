import type { ServiceItem } from "../lib/api";
import type { Tone } from "./home-model";

// What the Server pages say about the readings: a word and a tone for each
// meter, so "89%" also reads "Getting full", and which services run the
// hosting (they lead the list; the rest of the system's units fold away).
// Pure, tested in home-model.test.mjs.

export interface Reading { tone: Tone; word: string }

// Percent in use from which each meter needs a look (warn) and is in
// trouble (bad).
const limits = { cpu: [70, 90], memory: [80, 92], disk: [85, 95] } as const;
const words = {
  cpu: ["Normal", "Busy", "Overloaded"],
  memory: ["Normal", "High", "Almost full"],
  disk: ["Plenty of room", "Getting full", "Almost full"],
} as const;

export function meter(kind: keyof typeof limits, percent: number | null): Reading {
  if (percent === null) return { tone: "neutral", word: "Not measured" };
  const [warn, bad] = limits[kind];
  const [ok, high, full] = words[kind];
  return percent >= bad ? { tone: "danger", word: full } : percent >= warn ? { tone: "warning", word: high } : { tone: "success", word: ok };
}

export function uptimeReading(seconds: number | null): Reading {
  if (seconds === null) return { tone: "neutral", word: "Not measured" };
  return seconds < 600 ? { tone: "warning", word: "Restarted recently" } : { tone: "success", word: "Up" };
}

// The services a hosting server runs on, in the order they matter, with a
// name that says the job. Unit names vary a little between installs.
const hostingUnits: readonly { match: RegExp; title: string; software: string }[] = [
  { match: /^(lshttpd|lsws|openlitespeed)\.service$/, title: "Web server", software: "OpenLiteSpeed" },
  { match: /^httpd\.service$/, title: "Web server (Compat tier)", software: "Apache" },
  { match: /^(mariadb|mysqld|mysql)\.service$/, title: "Databases", software: "MariaDB" },
  { match: /^pdns\.service$/, title: "DNS", software: "PowerDNS" },
  { match: /^stalwart\.service$/, title: "Email", software: "Stalwart" },
  { match: /^(php[\d.]*-fpm|php-fpm)\.service$/, title: "PHP", software: "PHP-FPM" },
  { match: /^sifruno\.service$/, title: "Panel", software: "Sifruno" },
  { match: /^sifruno-broker\.service$/, title: "Panel helper", software: "Sifruno broker" },
  { match: /^sshd\.service$/, title: "SSH", software: "OpenSSH" },
  { match: /^crond?\.service$/, title: "Cron jobs", software: "cron" },
  { match: /^firewalld\.service$/, title: "Firewall", software: "firewalld" },
  { match: /^chronyd\.service$/, title: "Clock", software: "chrony" },
];

export interface HostingService { item: ServiceItem; title: string; software: string }

export function splitServices(items: readonly ServiceItem[]): { hosting: HostingService[]; other: ServiceItem[] } {
  const hosting: (HostingService & { rank: number })[] = [];
  const other: ServiceItem[] = [];
  for (const item of items) {
    const rank = hostingUnits.findIndex((u) => u.match.test(item.name));
    if (rank < 0) other.push(item);
    else hosting.push({ item, title: hostingUnits[rank].title, software: hostingUnits[rank].software, rank });
  }
  hosting.sort((a, b) => a.rank - b.rank);
  return { hosting: hosting.map(({ rank: _rank, ...rest }) => rest), other };
}

// A hosting service that is not running is a problem; another unit that is
// stopped is usually a one-shot job that ran and ended.
export function serviceReading(status: ServiceItem["status"], hosting: boolean): Reading {
  if (status === "running") return { tone: "success", word: "Running" };
  if (status === "stopped") return hosting ? { tone: "danger", word: "Stopped" } : { tone: "neutral", word: "Stopped" };
  if (status === "paused") return { tone: "warning", word: "Paused" };
  if (status === "pending") return { tone: "warning", word: "Starting or stopping" };
  return { tone: "neutral", word: "Unknown" };
}
