# A customer's first sign-in, and the setup message (u01-setup-welcome)

A customer's setup now ends on "Your login is ready" instead of jumping
to Websites. The welcome shows:

- the panel's address in full, with Copy address and a line saying to
  bookmark it;
- what each sign-in needs: the username, the password and the
  authenticator app's code (a passkey can be added on Account);
- who to ask when the phone or password is lost (the host, by name
  when one is set);
- buttons to Websites and Account.

A reload or Back in that tab shows the welcome again. A new setup link,
another login, or signing out (root's commit on this branch) ends it.
Setup refusals, and Account's answer for a login that was turned off,
name the host.

On the admin's side, the setup link step (New customer, New setup link,
Reset sign-in) gets "Copy message". It copies a message ready to send:
a greeting by name, the link on its own line, that it works once and for
24 hours, to have an authenticator app ready, the username, and where to
sign in afterwards.

`setup-welcome-proof.mjs` drives the built panel in Chromium at 390 px
(a touch phone) and 1440 px. It answers every `/api/` request in the
browser with JSON in the shapes the panel's parsers accept. The proof
checks the clipboard's real text, a refused copy, the welcome after a
reload, and that a different login never sees it.

```console
NODE_PATH=/opt/node22/lib/node_modules node setup-welcome-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json
```

`integrated-transcript.txt` is its run on `claude/ux-first-day`: 185
passed, 0 failed.

Screenshots:

- `a-1-welcome-named-390.png` and `a-1-welcome-named-1440.png`: the
  welcome when the host has a name;
- `b-1-welcome-unnamed-390.png`: the same with no host name set;
- `d1-refusal-named-390.png`: a used setup link, naming the host;
- `e-1-account-off-390.png`: Account for a login that was turned off;
- `f-1-copy-message-1440.png`: the admin's setup link step with Copy
  message and the message shown.
