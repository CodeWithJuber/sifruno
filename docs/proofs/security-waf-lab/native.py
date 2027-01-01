# Reads libmodsecurity's native audit log (parts A, H, Z) as the lab's
# sifruno-waf.conf writes it, one row per record:
#   host status method outcome rule-IDs uri
# with --sizes: each record's bytes and message count instead.
import re, sys

field = re.compile(r'\[(\w+) "((?:[^"\\]|\\.)*)"\]')
# A record starts at its A part: the boundary is not unique per request.
records, order = {}, []
current = part = None
for line in open(sys.argv[-1], encoding="utf-8", errors="replace"):
    m = re.match(r'^---(\w+)---([A-Z])--$', line.rstrip("\n"))
    if m:
        part = m.group(2)
        if part == "A":
            current = len(order)
            records[current] = {"A": "", "H": [], "bytes": 0}
            order.append(current)
        if current is not None:
            records[current]["bytes"] += len(line.encode())
        continue
    if current is None:
        continue
    records[current]["bytes"] += len(line.encode())
    if part == "A" and line.strip():
        records[current]["A"] = line.strip()
    elif part == "H" and line.startswith("ModSecurity: "):
        records[current]["H"].append(line.rstrip("\n"))
for key in order:
    r = records[key]
    if "--sizes" in sys.argv:
        print("%8d bytes, %4d messages" % (r["bytes"], len(r["H"])))
        continue
    a = r["A"].split()
    host = a[5] if len(a) > 5 else "?"
    ids, method, status, uri, refused = [], "-", "-", "", False
    for h in r["H"]:
        # The first of each field: a path in [uri] can copy fields after it.
        f = {}
        for k, v in field.findall(h):
            f.setdefault(k, v)
        refused = refused or h.startswith("ModSecurity: Access denied")
        if f.get("id") == "200030":
            parts = f.get("data", "").split(" ", 2)
            if len(parts) == 3:
                method, status, uri = parts
        elif "id" in f:
            ids.append(f["id"])
    outcome = "refused" if refused else ("let-through" if r["H"] else "no-details")
    print("%-15s %-4s %-6s %-12s %s  %s" % (host, status, method, outcome, " ".join(ids), uri[:48]))
