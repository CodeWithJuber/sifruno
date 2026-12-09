# u01 live proof: notes

Evidence (seen): transcript.txt, from `bash run.sh <u01 worktree>` on this container
(Ubuntu 24.04.5, OpenLiteSpeed 1.9.5, LSPHP 8.3.37) at 2026-12-08T23:10Z:
15 checks passed, 0 failed; the server's conf folder was identical afterwards
(cert/ and the Example vhost's htpasswd/htgroup left out of the backup and the
comparison, never read).

- `openlitespeed -t` exited 1 because of two [WARN] lines for the stock Example
  vhost (uid/gid of its html folder). Nothing was printed for sifruno-shop.
- The renderer accepts a document root only inside /home/<user>/, so run.sh
  renders /home/olsphpf/public_html and points that path at the temp dir with
  sed, as it does for /var/lib/sifruno-* and the log folder (diff in transcript).

Found on the first attempt (23:07Z, transcript not kept as proof): the render
helper failed on that doc root rule, the run had a blank vhconf, and the old
teardown restored only httpd_config.conf and its conf0 history. OpenLiteSpeed
had rewritten three of its own generated copies (conf/templates/ccl.conf.txt,
conf/templates/rails.conf.txt, conf/vhosts/Example/vhconf.conf.txt), and the
backup was deleted with the temp dir. They are text renderings OpenLiteSpeed
regenerates from the unchanged .conf files on each start. run.sh now restores
every differing file and removes any added one before it deletes the backup.

Not run: AlmaLinux 9 (comes with integration), the broker writing this file
(u02), a site whose folder is missing (u02 keeps it out of the render).
