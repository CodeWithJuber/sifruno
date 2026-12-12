# Decisions

Append-only — supersede an old choice with a NEW entry (`forge decide`), never an edit.

- **D-0001** (2026-12-11): PHP settings on a website: who may change them in the first slice? → Admin edits now; customer editing in a later slice behind its own review — safety is a must, the slice stays small enough for one person to review, and cPanel-like customer editing follows once the plan's limits are proven
- **D-0002** (2026-12-11): UX batch q from the audit: which findings now, with two free agent slots? -> u01 customer finds their own website's settings and problems (audit 1, 7, 10: Settings tab for customers with read-only PHP settings, website name opens the site, own failed backup in Needs attention); u02 admin finds website tools (audit 3, 11: header search Tools group for admins, sidebar Server-in-Server naming, Security links API tokens). Both S, no human review, disjoint web files. Deferred: disk quota (needs a broker op, review), cert renewal reason (4), moves list (5), per-site backups (6), email warning (8), old More screens (9, product call), customer contact details (12, review).
