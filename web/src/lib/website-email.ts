// The short word about a WordPress website's own email, where it matters:
// on the website's Overview, and beside the WordPress admin's email address
// on New website. WordPress sends its password resets by email, and the
// panel sets up no way for a website to send email, so they may not
// arrive. The sentences are the Email page's own (websiteEmail in
// email-page.ts), in the same reader's view, and the link opens the
// Email page's section that says it in full with the next step. Pure, so
// node tests check the words without a browser (website-email.test.mjs).

import { websiteEmail } from "./email-page";
import type { EmailView } from "./email-page";

export interface WebsiteEmailNote {
  title: string;
  text: string;
  link: { text: string; to: "/email"; hash: string };
}

const links: Record<EmailView, string> = {
  customer: "How to send it, on the Email page",
  admin: "More on the Email page",
};

// The Overview's note for a WordPress website. view: emailViewFor(the
// viewer's restricted), as the Email page itself picks its view, so the
// link lands on the words this note repeats.
export function wordpressEmailNote(view: EmailView): WebsiteEmailNote {
  const words = websiteEmail[view];
  return {
    title: "WordPress password resets may not arrive",
    text: `${words.notSent} ${words.step}`,
    link: { text: links[view], to: "/email", hash: words.section },
  };
}

// New website's hint under the WordPress admin's email address: what the
// address is for, then the same note.
export function adminEmailHint(view: EmailView): { text: string; link: WebsiteEmailNote["link"] } {
  const note = wordpressEmailNote(view);
  return { text: `WordPress sends password resets to this address. ${note.text}`, link: note.link };
}
