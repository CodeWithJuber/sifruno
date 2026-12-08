import json, sys
corpus, ours, php = (json.load(open(p)) for p in sys.argv[1:4])
def same(c, p):
    if c.lower() in ('off', '0', ''): return p in ('', '0')
    if c.lower() in ('on', '1'): return p == '1'
    return c == p
counts = {}
for c, o, p in zip(corpus, ours, php):
    line = c["Text"].replace("\n", " / ")
    applied = p["http"] == "200" and p["value"] != p["default"]
    if p["http"] != "200":
        verdict = "NOTE" if not o["carried"] else "FAIL"
        what = f"PHP-FPM answered {p['http']} (the request failed); the copy carries nothing" if not o["carried"] else f"PHP-FPM answered {p['http']}; the copy carries {o['value']!r}"
    elif o["carried"]:
        verdict = "PASS" if same(o["value"], p["value"]) else "FAIL"
        what = f"the copy carries {o['value']!r}, PHP-FPM applied {p['value']!r}"
    elif not applied:
        verdict = "PASS"
        what = f"not carried, and PHP-FPM kept its default {p['value']!r}"
    else:
        verdict = "REFUSED"
        what = f"PHP-FPM applied {p['value']!r}; the copy refuses it: {o.get('not_carried')}"
    counts[verdict] = counts.get(verdict, 0) + 1
    print(f"{verdict:8} {line}\n           {what}{'  [warning]' if o.get('warning') else ''}")
print("totals:", ", ".join(f"{k} {v}" for k, v in sorted(counts.items())))
