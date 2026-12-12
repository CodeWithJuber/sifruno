# Issue drafts (not opened)

These are drafts for the maintainer. I opened no issues. Each one covers an item that `study.md` section 10 judged **Later phase** or **Architecture change**. AGENTS.md asks that a new idea be proposed in an issue rather than built. Repository paths refer to `origin/main` b9780fa.

Each draft has a title, the problem, a proposal, evidence and open questions. "Verdict" repeats the study's judgement.

---

## 1. Resellers, plans and a FOSSBilling module

**Verdict:** Later phase (Phase 2).

**Problem.** Sifruno has one admin and customer logins. Limits are set per account, and there are no named plans. WHM, Plesk, DirectAdmin, CyberPanel and OpenPanel all have a reseller tier and plans. A host that sells through a billing system needs plans to map products to limits.

**Proposal.**
- Add named **Plans** (disk, memory, CPU, processes) under Customers. Each website points to a plan instead of carrying its own numbers.
- Wire the existing Reseller role from `internal/accesspolicy` to HTTP. A reseller sees only its own customers.
- Let the WHMCS module pick a plan and create the customer login.
- Add a FOSSBilling server manager after that.

**Evidence.**
- `internal/operator/README.md`, "Not done yet": "Resellers and plans (Phase 2)".
- `internal/accesspolicy/README.md`: the ServerAdmin, Reseller and AccountUser matrix exists but is not wired to HTTP.
- FOSSBilling's supported server managers are CWP, DirectAdmin, HestiaCP, Plesk and WHM/cPanel: https://docs.fossbilling.org/admin-guide/server-managers/others/
- OpenPanel's WHMCS module needs Enterprise: https://openpanel.com/docs/articles/extensions/openpanel-and-whmcs/
- Plesk reseller panel: https://docs.plesk.com/en-US/obsidian/reseller-guide/becoming-familiar-with-plesk/acquainting-yourself-with-the-plesk-interface.65101/

**Open questions.**
- Can a reseller make plans, or only use the admin's?
- Does a plan change apply at once to every website on it?
- Which billing systems come first after WHMCS?

---

## 2. Import Plesk, DirectAdmin and CyberPanel backup files

**Verdict:** Later phase.

**Problem.** "Move a website here" takes a cPanel server, a cPanel backup file, or another Linux server over SSH. Hosts often have only a backup file from Plesk, DirectAdmin or CyberPanel, with no SSH access to the old server.

**Proposal.**
- Add one adapter per archive format into the existing migration model.
- Each adapter fills the same "Not carried" list, with a reason per item.
- Show all sources on one chooser (study P4).

**Evidence.**
- `docs/migration-design.md`: one model, adapters, `NotCarried`, and the SSH path for Plesk, DirectAdmin, CyberPanel and HestiaCP.
- OpenPanel imports cPanel, CyberPanel, DirectAdmin and OpenPanel backups (Enterprise): https://openpanel.com/docs/admin/backups/cpanel/
- Virtualmin migrates cPanel, Plesk and DirectAdmin backup files: https://www.virtualmin.com/docs/development/api-programs/migrate-domain/

**Open questions.**
- Which format comes first, judged by what HostLelo's own servers have?
- Are mail and DNS records in these archives shown as "Not carried" until Stalwart and PowerDNS exist?

---

## 3. DNS zones in the panel (PowerDNS)

**Verdict:** Later phase (already decided).

**Problem.** Customers cannot see or edit DNS records in Sifruno. Every studied panel with shared hosting has a DNS editor.

**Proposal.**
- Add a "DNS" section inside Domains and SSL, backed by PowerDNS through typed broker operations.
- Include a quick-edit drawer from the website header (study U4).
- Until it exists, Domains and SSL shows "How to point this domain" (study gap ★14).

**Evidence.**
- `AGENTS.md`: `dnshost` is being replaced by PowerDNS.
- cPanel defaults to PowerDNS: https://docs.cpanel.net/whm/service-configuration/nameserver-selection/
- HestiaCP uses BIND: https://github.com/hestiacp/hestiacp

**Open questions.**
- Authoritative for customer domains only, or also for the panel's own name?
- Does Sifruno run its own nameservers, or offer only records to set elsewhere?

---

## 4. Containerised Postfix, Dovecot and Rspamd instead of Stalwart

**Verdict:** Architecture change; it reverses a decision.

**Problem.** The pasted blueprint proposes Postfix, Dovecot and Rspamd in containers for mail. AGENTS.md already names Stalwart as the replacement for `mailhost`.

**Proposal.** None. This draft records the question so it is decided once. The study recommends keeping Stalwart unless there is a concrete reason. Rspamd and Postfix are common in other panels, but no studied panel runs mail in containers.

**Evidence.**
- `AGENTS.md` ("Frozen and replaced code").
- DirectAdmin's Rspamd setup: https://docs.directadmin.com/other-hosting-services/preventing-spam/incoming-spam.html
- Enhance's Postfix email role: https://enhance.com/support/release-notes

**Open questions.**
- Is there a Stalwart limitation that the classic stack solves, such as an anti-spam feature or migrating Dovecot mailboxes?

---

## 5. Per-user rootless containers

**Verdict:** Architecture change.

**Problem.** The blueprint proposes running each user's sites in rootless Podman or Docker with cgroup v2 limits, as OpenPanel does. Sifruno isolates accounts as Linux users in systemd slices, with OpenLiteSpeed's own isolation.

**Proposal.** Decide whether containers add enough over systemd slices to be worth a container runtime, image updates, and a new set of broker operations. Meanwhile, ship the limits editor on the existing slices (study P6).

**Evidence.**
- `internal/hostaccounts/README.md`, "Resource limits": `SetPlan` writes `TasksMax`, `MemoryMax` and `CPUQuota` to the slice.
- `internal/olsweb/types.go`: `Isolation{Namespace, CGroups}`.
- OpenPanel: https://openpanel.com/docs/articles/containers/context/

**Open questions.**
- Which threat or customer need do slices not meet today?
- Would containers replace or sit beside the Compat tier?

---

## 6. PHP 5.6 for old sites

**Verdict:** Later phase, after a security policy.

**Problem.** Some cPanel sites still run PHP 5.6. Sifruno offers LSPHP 7.4 to 8.4, so these sites cannot move without code changes. HestiaCP ships 5.6 to 8.5.

**Proposal.**
- Write a policy first: which end-of-life versions are offered, for how long, and with what warning shown to the customer.
- Then decide whether a 5.6 runtime is offered at all.

**Evidence.**
- `internal/olsweb/types.go`, `PHPVersions`.
- PHP 5.6 reached end of life on 31 Dec 2018 and 7.4 on 28 Nov 2022: https://www.php.net/eol.php
- HestiaCP: https://github.com/hestiacp/hestiacp

**Open questions.**
- Is there an LSPHP 5.6 build that is still maintained?
- Does a move refuse a 5.6 site, or warn and move it onto 7.4?

---

## 7. Choose the web server per website

**Verdict:** Architecture change.

**Problem.** The blueprint proposes switching web server per domain. Sifruno has OpenLiteSpeed by default and an Apache + PHP-FPM Compat tier that is built but not switched on. Running both at once needs a front proxy or separate addresses.

**Proposal.** Decide whether the Compat tier is per server (as designed) or per website. If per website, it needs a design for ports 80 and 443 and certificate handling.

**Evidence.**
- `internal/hostweb` and `internal/hostwebruntime` READMEs.
- OpenPanel picks the web server per user: https://openpanel.com/docs/admin/accounts/users/
- RunCloud needs a new server to switch: https://runcloud.io/docs/openlitespeed-faq

**Open questions.**
- How many moved cPanel sites truly need Apache rather than OpenLiteSpeed's `.htaccess` support?

---

## 8. Deploy from Git (and from source in any language)

**Verdict:** Later phase.

**Problem.** The README's goal is "a developer deploys an app in any language with `git push`". Nothing does this yet. RunCloud, CyberPanel, Enhance and aaPanel (beta) deploy from Git. No studied panel uses Nixpacks.

**Proposal.**
- Phase it.
- First: Git deploys for PHP websites, as a "Git" section in Files, using broker operations for the clone and the deploy key.
- Later: other languages, which needs runtimes and ties in with draft 9.

**Evidence.**
- `README.md` (the goal list).
- RunCloud: https://runcloud.io/docs/deploy-web-applications-via-git
- CyberPanel: https://cyberpanel.net/KnowledgeBase/home/website-management-2/
- Plesk's Node.js wizard: https://docs.plesk.com/en/release-notes/

**Open questions.**
- Push to the server, or pull from GitHub with a webhook?
- Atomic deploys with a rollback?

---

## 9. App store with a compose editor

**Verdict:** Architecture change.

**Problem.** 1Panel, aaPanel and OpenPanel let users run container apps from a store or a compose file. A compose file is free-form configuration run as root, which does not fit "every root action is one fixed, typed broker operation".

**Proposal.** Decide whether Sifruno hosts containers at all. If yes, design a fenced runtime: rootless, with a curated list of apps as typed operations rather than arbitrary compose.

**Evidence.**
- `AGENTS.md` (the broker rule).
- 1Panel: https://1panel.pro/docs/v2/changelog/
- aaPanel beta: https://www.aapanel.com/forum/d/26383-aapanel-8290-beta-released-on-02-dec-2026

**Open questions.**
- Who updates app images, and who is responsible when an app is breached?

---

## 10. Read-only AI help ("Explain this error")

**Verdict:** Later phase.

**Problem.** Plesk 18.0.83 adds "Ask AI" to failed tasks, and cPanel 138 adds cPanel AI. Sifruno's errors already give what, why, next and Technical details, and `internal/budget` guards AI spending.

**Proposal.**
- Add an "Explain this" button on an error or a log excerpt. It sends only that text to a model the admin configures and shows the answer.
- It changes nothing on the host. A drawer can hold it (study U4).

**Evidence.**
- `internal/budget/budget.go`.
- Plesk: https://docs.plesk.com/en/release-notes/
- cPanel: https://www.cpanel.net/blog/products/introducing-cpanel-ai-in-cpanel-whm-v138/

**Open questions.**
- Which provider, and who pays?
- Can a customer use it, or only the admin?
- How are secrets kept out of what is sent?

---

## 11. AI that acts on the host (MCP server for the panel API)

**Verdict:** Architecture change.

**Problem.** The README's goal includes "an AI agent can do the same through the API". Every API token has full admin access today.

**Proposal.**
- First, token scopes (per website, read-only and so on) and an audit log.
- Then an MCP server that exposes the panel's API actions, each mapped to existing typed operations, with a confirmation for changes.

**Evidence.**
- `internal/operator/README.md`, "Not done yet": token scopes and an audit log.
- `README.md` (goals).
- 1Panel manages its own MCP service: https://1panel.pro/docs/v2/changelog/

**Open questions.**
- Does a person confirm every change, or can routine ones run alone?
- How is an agent's action shown in Activity?

---

## 12. CLI parity with the panel

**Verdict:** Later phase.

**Problem.** OpenPanel promises that "anything you can click in OpenAdmin, you can also run from the terminal". HestiaCP has a `v-*` command per function. `panelctl` covers accounts, sites, moves and a few more, but not every panel action.

**Proposal.** Keep a list of panel actions and a test that each has an API route and a `panelctl` command. Fill gaps as screens are built.

**Evidence.**
- `cmd/panelctl`.
- https://openpanel.com/
- https://hestiacp.com/docs/reference/cli

**Open questions.**
- Is `panelctl` meant for admins on the server only, or also as a remote client with a token?

---

## 13. A terminal in the browser

**Verdict:** Architecture change.

**Problem.** RunCloud added a Web Terminal, and cPanel has Terminal in its classic theme. A terminal runs commands outside the broker's typed operations and needs a new frontend dependency (xterm.js).

**Proposal.** Decide whether a customer shell, as the customer's own Linux user without root, is offered in the browser. Today SFTP with keys exists.

**Evidence.**
- RunCloud: https://community.runcloud.io/latest
- `AGENTS.md` (the broker and dependency rules).

**Open questions.**
- Admin only, customer only, or both?
- Is the session recorded?

---

## 14. Reseller white-label branding

**Verdict:** Later phase (with resellers).

**Problem.** DirectAdmin lets the admin recolour and reshape the panel, and WHM sets a theme per package. Sifruno will need per-reseller branding once resellers exist.

**Proposal.** Start with one host-wide "Your business" setting now (study P12, a current-phase item). Add per-reseller logo, name and colour with draft 1.

**Evidence.**
- https://docs.directadmin.com/directadmin/skins-and-templates/evolution.html
- https://docs.cpanel.net/knowledge-base/cpanel-product/how-to-enable-the-meridian-theme/

**Open questions.**
- A custom panel address per reseller?
- How far can colours change while keeping the V3 brand rules?

---

## 15. New UI libraries: code editor, terminal, topology and live updates

**Verdict:** Architecture change (dependencies).

**Problem.** The blueprint names Monaco, xterm.js, React Flow and server-sent events. None is in `web/package.json`. AGENTS.md makes the current dependencies the approved list.

**Proposal.** Decide each on its own merits:
- **Server-sent events** for live job progress (moves, backups) has the clearest use.
- **Monaco** is heavy; a lighter editor may do for the file manager.
- **xterm.js** goes with draft 13.
- **React Flow** has little to show on a single server.

**Evidence.**
- `web/package.json`.
- `AGENTS.md` ("The dependencies already in … are the approved list").

**Open questions.**
- Bundle size on a slow line? (The panel's Websites list first paint on Slow 3G is 5.8 s, per `CHANGELOG.md`.)

---

## 16. CPU and memory use per website

**Verdict:** Later phase.

**Problem.** Customers see disk and traffic, but only the *limits* for CPU and memory. Enhance shows usage history per website. A HestiaCP user complains that users cannot see their own CPU and RAM.

**Proposal.** Read CPU and memory from each account's systemd slice through a typed broker operation, and show them on Overview and the customer Home next to the limits.

**Evidence.**
- `internal/hostaccounts/README.md`.
- https://enhance.com/support/release-notes
- https://lowendtalk.com/discussion/205141/looking-for-low-cost-or-free-hosting-panel-with-per-user-cpu-ram-limits-and-gui-usage-view

**Open questions.**
- How much history to keep, and where?

---

## 17. Manage several servers from one panel

**Verdict:** Later phase (not on the roadmap).

**Problem.** The blueprint's admin sidebar has a "cluster" group. Enhance runs one panel over many servers with roles, and CyberPanel 3.0.11 added a Multi-Server Manager add-on. Sifruno manages one server.

**Proposal.** None for now. Record it so the single-server assumption is explicit in the design.

**Evidence.**
- https://enhance.com/support/release-notes
- https://cyberpanel.net/KnowledgeBase/home/change-logs/

**Open questions.**
- Would HostLelo run several Sifruno servers that need one customer list?
