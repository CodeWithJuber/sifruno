# Diagrams

The pictures in the guides. Each `.svg` here is made from a file of the same
name in [`source/`](source/) by [Archify](https://github.com/tt-a1i/archify)
(Apache-2.0), which lays it out, then by `flatten.mjs`, which gives it the
brand's colours and typeface in light and dark and leaves out everything a
still picture does not need. Archify is a drawing tool on the writer's own
computer: nothing of it is in this repository, the panel or a release.

To change a picture, change its source and make the `.svg` again. With a
checkout of Archify in `$ARCHIFY`, a Chromium at `$CHROME`, and Playwright
installed:

```bash
work="$(mktemp -d)"
name=architecture type=architecture   # the type is the source's "diagram_type"
export ARCHIFY_CHROME="$CHROME" SIFRUNO_PROOF_CHROME="$CHROME"
node "$ARCHIFY/archify/bin/archify.mjs" finalize "$type" "docs/diagrams/source/$name.json" "$work/$name.html" --quality showcase --json
node "$ARCHIFY/archify/bin/export-svg.mjs" "$work/$name.html" "$work/$name.svg" auto
node docs/diagrams/flatten.mjs "$work/$name.svg" "docs/diagrams/$name.svg" "What the picture says, in a sentence"
```

A picture shows what the code does today. When a change moves an arrow, the
picture changes in the same pull request.

The colours mean the same thing in every picture:

| In the source | In the pictures |
| --- | --- |
| `frontend` | A person, or the browser they use |
| `backend` | A Sifruno program that does not run as root |
| `security` | What runs as root, or decides whether something may happen |
| `cloud` | A service on the server, such as the web server |
| `database` | What is kept: files, records, backups |
| `messagebus` | Something that waits for its turn |
| `external` | What is not on this server |
