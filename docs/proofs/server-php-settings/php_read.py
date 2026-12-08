import json, os, subprocess, sys, time, pwd
corpus = json.load(open(sys.argv[1])); out_path = sys.argv[2]
ini = "/var/www/difftest/.user.ini"
www = pwd.getpwnam("www-data")
def ask(name):
    time.sleep(1.2)
    r = subprocess.run(["curl", "-s", "-m", "10", "-w", "\n%{http_code}", "-H", "Host: diff.example.test",
                        "http://127.0.0.1:8090/index.php?n=" + name], capture_output=True, text=True)
    body, _, code = r.stdout.rpartition("\n")
    return (json.loads(body)["value"] if code == "200" else None), code
results = []
for c in corpus:
    if os.path.exists(ini): os.remove(ini)
    base, _ = ask(c["Name"])
    with open(ini, "w") as f: f.write(c["Text"] + "\n")
    os.chown(ini, www.pw_uid, www.pw_gid)
    value, code = ask(c["Name"])
    results.append({"default": base, "value": value, "http": code})
os.remove(ini)
json.dump(results, open(out_path, "w"))
