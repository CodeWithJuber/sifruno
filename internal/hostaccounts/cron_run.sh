# Managed by Sifruno; the Panel helper writes this file again when it starts.
#
# A crontab line the panel writes has the shell that crond starts become
# "/bin/sh THIS-FILE NAME", as the website's user; root never runs it. NAME is
# the job's record, and the job's command comes in the variable c, not as an
# argument: a job that counts itself (pgrep -f) finds its command once, as
# under crond. This runs the command as crond would have, with /bin/sh -c, and
# keeps how it ended in ~/.sifruno-cron (internal/hostaccounts/README.md,
# Scheduled jobs). Nothing here may keep the command from running: a record
# that cannot be written is left out.
exec 2>/dev/null
f=$1 j=$c
# The command sees the variables that crond gave it and no other.
unset c
# bash counts its own levels; the command's shell counts from none, as under crond.
unset SHLVL
d=~/.sifruno-cron
[ -d "$d" ] || mkdir -m 700 "$d"
# A job's first run makes room for its record: the 200 files renewed last stay
# (two for each of at most 50 jobs, and as many again), so the records of jobs
# that were changed or removed go.
[ -e "$d/$f.run" ] || ls -t "$d" | tail -n +199 | while read -r o; do
  case $o in
    ????????????????.run | ????????????????.end) rm -f "$d/$o" ;;
  esac
done
b=$(date +%s)
# "1<>" writes over the file's start without emptying it first, so a record
# that is there can be renewed when the website's disk limit is used up.
echo "$$ $b" 1<>"$d/$f.run"
# The command's exit code goes to r first, then the end of what it printed:
# tail writes only once every writer has closed the pipe. setsid makes the
# command's shell the leader of its session and group, as crond does, so a
# job that ends its own group does not end this.
r=$({ { setsid /bin/sh -c "$j" 2>&1 3>&-; echo "$?" >&3; } | tail -c 2000; } 3>&1)
s=${r%%[!0-9]*}
# No code: the shells could not be started. The mark above stays, and the
# panel says that the job was stopped.
[ -n "$s" ] || exit 1
# What a job that worked printed is not kept.
[ "$s" != 0 ] || r=0
printf '%s\0' "$b $(date +%s) $r" 1<>"$d/$f.end"
# The mark goes, unless a later run of the job has put its own there.
read -r p <"$d/$f.run" && [ "$p" = "$$ $b" ] && echo 0 1<>"$d/$f.run"
exit "$s"
