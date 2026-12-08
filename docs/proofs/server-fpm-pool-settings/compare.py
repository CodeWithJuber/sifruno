# Sifruno's reading of each pool case beside PHP-FPM's, for run.sh.
#   compare.py corpus.json sifruno-read.json php-read.json
import json, sys

corpus, ours, php = (json.load(open(p)) for p in sys.argv[1:4])


def same(c, p):
    if c.lower() in ("off", "0", ""):
        return p in ("", "0")
    if c.lower() in ("on", "1"):
        return p == "1"
    return c == p


counts = {}
for c, o, p in zip(corpus, ours, php):
    lines = " / ".join(c["Lines"])
    if not p["starts"] and o["carried"]:
        # fpm_conf_set_boolean took only "1" and "" before PHP 8.2.19 and
        # 8.3.7; from them on it takes 0, yes, true, on, no, none, false
        # and off as well (php-src, read at those tags, not run here).
        verdict = "NEWER"
        what = f"PHP-FPM 8.3.6 does not start with it ({p['error']}); PHP-FPM 8.2.19, 8.3.7 and later take it, and the copy carries {o['value']!r} as they read it"
    elif not p["starts"]:
        verdict = "PASS"
        what = f"PHP-FPM does not start with it ({p['error']}); the copy carries nothing: {o.get('not_carried')}"
    elif p["http"] != "200":
        verdict = "FAIL" if o["carried"] else "NOTE"
        what = f"PHP-FPM answered {p['http']} (the request failed); the copy carries {o['value']!r}" if o["carried"] else f"PHP-FPM answered {p['http']} (the request failed); the copy carries nothing"
    elif o.get("own"):
        verdict = "OWN"
        what = f"PHP-FPM applied {p['value']!r}: where the old server keeps its own things; the plan notes that this server's PHP keeps the site's in its own folders"
    elif o["carried"]:
        verdict = "PASS" if same(o["value"], p["value"]) else "FAIL"
        what = f"the copy carries {o['value']!r}, PHP-FPM applied {p['value']!r}"
    elif p["value"] == p["default"]:
        verdict = "PASS"
        what = f"not carried, and PHP-FPM kept its default {p['value']!r}" + (f": {o['not_carried']}" if o.get("not_carried") else "")
    elif o.get("warning"):
        verdict = "REFUSED"
        what = f"PHP-FPM applied {p['value']!r}; the copy does not carry a file PHP runs before or after every script, and the plan lists it to check before cutover"
    else:
        verdict = "REFUSED"
        what = f"PHP-FPM applied {p['value']!r}; the copy refuses it: {o.get('not_carried')}"
    counts[verdict] = counts.get(verdict, 0) + 1
    print(f"{verdict:8} {lines}\n           {what}")
print("totals:", ", ".join(f"{k} {v}" for k, v in sorted(counts.items())))
