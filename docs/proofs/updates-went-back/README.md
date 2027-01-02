# The Updates page after an update that did not work

Run 2027-01-02 in Chromium against the built panel, at 1280 and 390 px. The answers of the API are stand-ins made in the browser; no server and no update ran. What the installer itself does is proved by `scripts/devvm/proof.sh update-failed`.

- [An update that went back by itself](back-1280.png) ([phone](back-390.png)): the page names the release that did not start and the one that runs, and does not announce the first as ready again.
- [An update still going on](going-1280.png) while the panel already is the new release: not called installed.
- [An update that ended with an error](half-390.png) after the panel had become the new release.

[transcript.txt](transcript.txt) lists the checks; [updates-went-back.mjs](updates-went-back.mjs) makes them.
