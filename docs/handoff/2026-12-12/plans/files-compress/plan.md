# Batch files-compress

Change: Files tab: Compress a folder, or ticked names in one folder, into a .zip beside them. New sitefiles op compress run by the unprivileged files helper as the site user; the hostaccounts broker passes it (needs human review: root broker); one new website files API route and its customer route entry (needs human review: permissions); the panel's Compress action with what/why/next errors.
Base: 927cc0aa69b94f0ef0fc9df9c44028fd7771d63c

## u01-internal-api

Owns (only this unit edits these): internal/api/customer_routes.go, internal/api/website_files.go, internal/api/website_files_test.go, internal/hostaccounts/client_files.go, internal/hostaccounts/files.go, internal/hostaccounts/files_fake_test.go, internal/hostaccounts/files_http.go, internal/hostaccounts/files_store_linux_test.go, internal/hostaccounts/store_files.go, internal/sitefiles/protocol.go, internal/sitefiles/protocol_test.go, internal/sitefiles/serve_linux.go, internal/sitefiles/serve_linux_test.go, internal/sitefiles/serve_other.go, web/src/FileManager.tsx, web/src/SiteFiles.tsx, web/src/lib/activity-words.test.mjs, web/src/lib/activity-words.ts, web/src/lib/customer-routes.json, web/src/lib/files-api.test.mjs, web/src/lib/files-api.ts
May read: web/src/WebsitesPage.tsx, web/src/lib/format.ts, web/src/lib/sites-api.ts
Done when: node --test web/src/lib/files-api.test.mjs passes, and only owned files changed.
