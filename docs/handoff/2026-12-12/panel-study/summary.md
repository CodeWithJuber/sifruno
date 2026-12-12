# Summary: what top hosting panels do, and what Sifruno should do next

Study date 2026-12-09. Full study, sources and the blueprint check: `/tmp/claude-0/s/454673829483/scratchpad/panel-study/study.md`. Issue drafts: `/tmp/claude-0/s/454673829483/scratchpad/panel-study/issue-drafts.md`. Numbers in brackets point to the study's sources.

Sifruno baseline: `origin/main` **b9780fa**. PR #72 merged during the study and already added a customer Home, search boxes on the admin lists, a Customer column, and a website page that names its customer. Those are no longer gaps.

## Main findings

1. **The admin/customer confusion is solved in the best panels by three things together.** They keep two shells with one sign-in. They show the role at all times: DirectAdmin gives each access level its own colour [62]. They give a one-click "log in as" from each customer row, with a banner and a return button: Enhance's yellow banner has "Return to Admin" [134]. Virtualmin's "no way back" is the anti-pattern [117]. Sifruno already has "View as customer" with a banner and "Back to admin view". It lacks the entry from the Websites row and the host's own name.
2. **"No search box" is solved by one search that finds things *and* actions.** WHM's search finds accounts by username or domain [33]. cPanel's new Meridian theme and CyberPanel 2.4.8 both use a ⌘K palette that offers actions, filtered by permission [28] [41] [75]. Sifruno's Ctrl+K finds websites, pages and actions, but not customers, and its actions only open pages.
3. **"Long scroll" is solved by objects, not tool walls.** The best panels use a list of websites, then one page per website with tabs: Meridian [41], CyberPanel's Site Workspace [76], Plesk's domain card [58]. The menu is short and names jobs; CyberPanel dropped its accordions [75]. Sifruno already works this way: 8 menu items and 8 tabs per website. Keep it.
4. **The jobs where WHM still beats Sifruno** are "New customer" in one form [169], changing quota and limits per row [35], suspend with a reason [170], email notices [171], moving many accounts at once [36], and an update button [37] [38].
5. **cPanel import, by the three questions.** cPanel, Plesk and DirectAdmin move many accounts, including email, but need root SSH [36] [49] [66] [67]. Enhance, OpenPanel and Virtualmin take a backup file, one account at a time, with no root needed [132] [146] [118]. Sifruno moves one website at a time; mail and DNS stay on the old server. Its "Not carried" list with reasons matches the best reporting (Plesk's pre-check [49], OpenPanel's import log [146]).
6. **The pasted overview is mostly right, with four errors.** HestiaCP's Add Web Domain has no SSL checkbox (SSL comes later) [93]. CyberPanel has had no accordion since 2.4.8 [75]. CloudPanel also offers Static HTML [126]. Virtualmin's Webmin toggle is shown only to the master admin [123].
7. **Blueprint verdicts.** These fit now as UX: Ctrl+K actions, an "Add a website" chooser, the website tabs plus a restore timeline, the limits editor, the website switcher, banner polish, a logs drawer, and per-item "Technical details". These belong to a later phase: resellers and billing (already Phase 2), archive importers for other panels, PowerDNS, Git deploys, CLI parity, read-only AI help, and PHP 5.x after a security policy. These are architecture changes for the maintainer to decide: per-user containers, containerised Postfix and Dovecot (which reverses Stalwart), per-domain web server, an app store with compose, AI that acts on the host, a browser terminal, and new UI libraries (Monaco, xterm.js, React Flow).

## Latest versions (as of 2026-12-09)

| Panel | Version | Date |
| --- | --- | --- |
| cPanel & WHM | 138.0.37 (RELEASE); LTS 134.0.86 | 2026-12-05 |
| Plesk Obsidian | 18.0.83 | 2026-12-08 |
| DirectAdmin | 1.716 (1.717 not yet released) | 2026-12-01 |
| CyberPanel | 3.0.22 | 2026-12-04 (additions 12-06) |
| HestiaCP | 1.10.10 | 2026-11-24 |
| aaPanel | 8.0.8 stable; 8.29.0 beta | 2026-11-23; 2026-12-02 |
| Webmin / Virtualmin | 2.680 / 8.3.0 | 2026-11-21 / 2026-09-29 |
| CloudPanel | 2.5.4 | 2026-07-01 |
| Enhance | 12.29.2 | 2026-12-06 |
| RunCloud | SaaS (agent packages) | 2026-12-03 |
| OpenPanel | 2.0.32 | 2026-12-02 |
| 1Panel | v2.5.1 | 2026-11-12 |

## Top 15 gaps

| # | Role | Gap, and the menu name | Priority |
| --- | --- | --- | --- |
| 1 | Admin | **Customers › New customer**: name, email, first website and limits in one job. Today: make a website, then a login, then copy a link | must |
| 2 | Admin | **Website › Settings › Limits**: disk, memory, CPU, processes. The broker already has `SetPlan` and `SetWeb` | must |
| 3 | Admin | **Suspend…** with a reason, per website and per customer | must |
| 4 | Admin | **Settings › Notifications**: email the sign-in link; alert on failed backups, full disks, expiring certificates | must |
| 5 | Admin | **Move websites here**: several from one cPanel server, one report, "Not carried" first | must |
| 6 | Customer | **Backups › Restore**, or "Ask your host to restore this backup" | must |
| 7 | Customer | The host's **name and contact** (set in Settings › Your business), wherever "Contact your host" appears | must |
| 8 | Admin | **Activity** as an audit log: who, what, when | should |
| 9 | Admin | **Server › Updates**: version, "Update available", a button, an email | should |
| 10 | Customer | **Website › Settings › PHP**: version, memory, upload size, run time | should |
| 11 | Customer | **Files**: extract, compress, copy, move, search | should |
| 12 | Customer | A **website switcher** in the website header | should |
| 13 | Admin | **Ctrl+K** finds customers; View as customer and Suspend… from search and from the Websites row | should |
| 14 | Customer | **How to point this domain**: the records to set, with Copy | should |
| 15 | Admin | **Settings › Panel address**: the panel's name and certificate without SSH | should |

Later, or a maintainer decision: Email (Stalwart), DNS zones (PowerDNS), Security page (firewall, brute force, malware scan), WordPress tools, plans and resellers (Phase 2), Git deploys, containers.

## Not confirmed

- **Versions:** cPanel 139's tier; DirectAdmin 1.717 (shown as "2026-12-??").
- **Enhance:** its own docs could not be read with the research tool, so its impersonation and menu come from hosts' pages.
- **Workflows:** how WHM and HestiaCP return from "log in as"; PHP per folder outside Plesk; CloudPanel's updates; RunCloud's roles, firewall and 2FA.
- **Licences and stacks:** the exact licences of CyberPanel, HestiaCP and 1Panel; whether 1Panel's container ports are public.
- **Blueprint items:** Nixpacks, mail in containers, and Blesta or HostBill modules. None of these was documented for any studied panel.
- **Sifruno:** I read the code. I did not run the panel or the dev VM.
