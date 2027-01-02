import { createContext, useContext } from "react";
import type { Problem } from "@/components/problem-alert";
import { CustomersApiError } from "@/lib/customers-api";
import type { CustomerList, CustomerLogin } from "@/lib/customers-api";
import { WebsitesApiError } from "@/lib/websites-api";


// What the Customers list (Customers.tsx) and one customer's page
// (CustomerPage.tsx) share.

export const Mine = createContext(false);
export const useMine = () => useContext(Mine);

export const panel = "rounded-lg border border-border bg-card";
// From this share of the logins the server keeps, the count is shown.
export const nearFull = 0.8;

export function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof CustomersApiError || error instanceof WebsitesApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  if (error instanceof Error && error.message) return { what, why: error.message, next: "Reload the page and try again.", technical: error.name, status: 0 };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: "unknown error", status: 0 };
}

// The websites list says "Your websites" when it cannot be read, which is
// right for a reseller (mine). An admin reads about everyone's here.
export const websitesUnread = "The websites could not be loaded.";
export const sitesUnread = (problem: Problem, mine: boolean): Problem => mine ? problem : { ...problem, what: websitesUnread };

// ---- Behaviour --------------------------------------------------------------

// A change the admin confirms in the dialog. "off" signs the customer out,
// so it is confirmed; turning a login on again is not.
// add: a website to pick for a customer that does not have it yet.
export type Change = { kind: "websites" | "link" | "remove" | "off"; login: CustomerLogin; add?: string };
// What was done, and after a removed login how many websites no customer
// login can open any more.
export type Notice = { text: string; unowned: number };
// The profile: the name and contact email the admin keeps for a login.
export type Profile = { name: string; email: string };
export type Outcome<T> = { ok: true; value: T } | { ok: false; problem: Problem; field?: "username" | "websites" | "name" | "email" };

// The people a customer added have logins of their own, and count for the
// server; a reseller's number is of customers.
export const loginCount = (list: CustomerList) => list.items.reduce((sum, login) => sum + 1 + login.people.length, 0);

export const inlineLink = "wrap-anywhere text-primary underline underline-offset-4 hover:decoration-2";
