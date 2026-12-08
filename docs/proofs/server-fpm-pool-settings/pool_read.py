# PHP-FPM's own reading of each corpus case, for run.sh.
#   pool_read.py corpus.json write        writes each case as a pool file
#   pool_read.py corpus.json read OUT     asks PHP-FPM what each one set
# Each case is pool cNN in /etc/php/8.3/fpm/pool.d/sifruno-case-NN.conf,
# the folder Sifruno reads a Debian or Ubuntu server's pools from. A case
# PHP-FPM refuses (php-fpm -t) is reported as such; the others run in one
# PHP-FPM beside a pool with no PHP lines, whose values are the defaults,
# and nginx hands each request to the pool its query names.
import json, os, subprocess, sys, time

corpus = json.load(open(sys.argv[1]))
P = "/var/www/fpmproof"
D = "/etc/php/8.3/fpm/pool.d"


def case_file(i):
    return f"{D}/sifruno-case-{i:02d}.conf"


def pool(name, lines):
    return (f"[{name}]\nuser = www-data\ngroup = www-data\nlisten = /run/php/sifruno-{name}.sock\n"
            "listen.owner = www-data\nlisten.group = www-data\npm = static\npm.max_children = 1\n"
            + "".join(line + "\n" for line in lines))


if sys.argv[2] == "write":
    for i, c in enumerate(corpus):
        with open(case_file(i), "w") as f:
            f.write(pool(f"c{i:02d}", c["Lines"]))
    sys.exit(0)

out_path = sys.argv[3]
env = dict(os.environ, SIFRUNO_PROOF_VARS="2500")
results = []
for i, c in enumerate(corpus):
    conf = f"{P}/test.conf"
    with open(conf, "w") as f:
        f.write(f"[global]\npid = {P}/test.pid\nerror_log = {P}/test.log\ninclude = {case_file(i)}\n")
    r = subprocess.run(["php-fpm8.3", "-t", "-y", conf], capture_output=True, text=True, env=env)
    error = ""
    if r.returncode != 0:
        lines = [l for l in (r.stderr + r.stdout).splitlines() if "ERROR" in l]
        error = lines[0].split("ERROR: ", 1)[-1] if lines else "php-fpm -t failed"
    results.append({"starts": r.returncode == 0, "error": error})
os.remove(f"{P}/test.conf")

os.makedirs(f"{P}/cases", exist_ok=True)
with open(f"{P}/cases/index.php", "w") as f:
    f.write("<?php header('Content-Type: application/json');\n"
            "echo json_encode(['value' => ini_get($_GET['n'] ?? '')], JSON_UNESCAPED_SLASHES), \"\\n\";\n")
with open(f"{P}/cases/waf.php", "w") as f:
    f.write("<?php\n")
subprocess.run(["chown", "-R", "www-data:www-data", f"{P}/cases"], check=True)
with open(f"{P}/cases.conf", "w") as f:
    f.write(f"[global]\npid = {P}/cases.pid\nerror_log = {P}/cases.log\n")
    for i, r in enumerate(results):
        if r["starts"]:
            f.write(f"include = {case_file(i)}\n")
    f.write(pool("base", []))
with open(f"{P}/cases-nginx.conf", "w") as f:
    f.write(f"""user www-data;
pid {P}/cases-nginx.pid;
error_log {P}/cases-nginx-error.log;
events {{}}
http {{
    access_log off;
    server {{
        listen 127.0.0.1:8097;
        root {P}/cases;
        location ~ \\.php$ {{
            include /etc/nginx/fastcgi_params;
            fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
            fastcgi_pass unix:/run/php/sifruno-$arg_c.sock;
        }}
    }}
}}
""")
subprocess.run(["php-fpm8.3", "-y", f"{P}/cases.conf"], check=True, env=env)
subprocess.run(["nginx", "-c", f"{P}/cases-nginx.conf"], check=True)
time.sleep(1.5)


def ask(pool_name, name):
    r = subprocess.run(["curl", "-s", "-m", "10", "-w", "\n%{http_code}",
                        f"http://127.0.0.1:8097/index.php?c={pool_name}&n={name}"], capture_output=True, text=True)
    body, _, code = r.stdout.rpartition("\n")
    return (json.loads(body)["value"] if code == "200" else None), code


try:
    for i, (c, r) in enumerate(zip(corpus, results)):
        r["default"], _ = ask("base", c["Name"])
        if r["starts"]:
            r["value"], r["http"] = ask(f"c{i:02d}", c["Name"])
finally:
    for pid in (f"{P}/cases-nginx.pid", f"{P}/cases.pid"):
        if os.path.exists(pid):
            subprocess.run(["kill", "-QUIT", open(pid).read().strip()])
json.dump(results, open(out_path, "w"))
