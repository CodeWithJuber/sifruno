// How many mailboxes, databases and domains a plan lets the customers of one
// website have (internal/api/plan_counts.go). The server refuses one more;
// the words here say so before it is asked. And how much traffic a month it
// names for a website, in GiB, which stops nothing. Pure pieces; no React.

export interface PlanCounts { max_mailboxes: number; max_databases: number; max_domains: number; traffic_gib: number }
export type PlanCount = Exclude<keyof PlanCounts, "traffic_gib">;

// In the order the form and the sentences name them. tool: what the plan
// leaves out when its customers have none of it.
export const planCounts: readonly { id: PlanCount; label: string; one: string; many: string; hint?: string; tool: string }[] = [
  { id: "max_mailboxes", label: "Mailboxes", one: "mailbox", many: "mailboxes", tool: "email" },
  { id: "max_databases", label: "Databases", one: "database", many: "databases", tool: "databases" },
  { id: "max_domains", label: "Extra domains", one: "extra domain", many: "extra domains", hint: "Beside the website’s main one. With and without www is one domain.", tool: "domains" },
];
export const noPlanCounts: PlanCounts = { max_mailboxes: 0, max_databases: 0, max_domains: 0, traffic_gib: 0 };
export const maxPlanCount = 1000;
export const maxPlanTraffic = 1024 ** 2;

const counted = (id: PlanCount, n: number) => {
  const { one, many } = planCounts.find((c) => c.id === id)!;
  return `${n} ${n === 1 ? one : many}`;
};

// "50 GB of traffic a month. Up to 5 mailboxes, 2 databases and 3 extra
// domains on a website." and "" when the plan names no number. What it leaves
// out altogether is said there.
export function planCountsSentence(plan: Partial<PlanCounts>, toolsOff: readonly string[] = []): string {
  const parts = planCounts.filter((c) => plan[c.id] && !toolsOff.includes(c.tool)).map((c) => counted(c.id, plan[c.id]!));
  const traffic = plan.traffic_gib ? `${plan.traffic_gib.toLocaleString("en")} GB of traffic a month.` : "";
  const last = parts.pop();
  return [traffic, last && `Up to ${parts.length ? `${parts.join(", ")} and ${last}` : last} on a website.`].filter(Boolean).join(" ");
}

// The domains a website has beside its main one: a name with and without www
// is one, as the server counts them.
export function extraDomains(main: string, aliases: readonly string[]): number {
  const bare = (name: string) => name.replace(/^www\./, "");
  const names = new Set(aliases.map(bare));
  names.delete(bare(main));
  return names.size;
}

// A number in the plan's form: empty is no number.
export function readPlanCount(text: string, most = maxPlanCount): number | undefined {
  const value = text.trim();
  if (!value) return 0;
  const n = /^\d{1,7}$/.test(value) ? Number(value) : 0;
  return n >= 1 && n <= most ? n : undefined;
}
export const planCountText = (n: number) => n ? String(n) : "";

// Where a website stands to its plan's number, or nothing when the plan names
// none. full: this viewer cannot add one more. Only a customer's view is held
// to it. host: who the customer asks.
export interface PlanRoom { full: boolean; words: string }
export function planRoom(plan: Partial<PlanCounts> | undefined, id: PlanCount, has: number, restricted: boolean, host: string): PlanRoom | undefined {
  const most = plan?.[id];
  if (!most) return undefined;
  if (has < most) return { full: false, words: `This website has ${has} of the ${counted(id, most)} its plan allows.` };
  if (!restricted) return { full: false, words: `This website has ${counted(id, has)}, and its plan allows its customers ${most}. You can add more.` };
  return { full: true, words: `This website’s plan allows ${counted(id, most)}, and it has ${has}. To add another, remove one you do not need, or ask ${host} for a larger plan.` };
}
