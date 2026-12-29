import { spawnSync } from "node:child_process";

// cleanBash runs bash for a test with none of this computer's shell setup.
// Bash reads ~/.bashrc even for -c when it takes itself to be started by a
// network daemon (SSH_CLIENT, or a socket on stdin, as spawnSync's is),
// reads BASH_ENV, and takes functions and options from the environment.
// What a distribution's files print there is not the script's output. So
// bash starts with --norc and only PATH, HOME, TMPDIR and env.
export function cleanBash(args, { bash = "bash", env = {}, ...options } = {}) {
  const { PATH, HOME, TMPDIR } = process.env;
  return spawnSync(bash, ["--noprofile", "--norc", ...args], {
    encoding: "utf8",
    ...options,
    env: { PATH, HOME, ...(TMPDIR && { TMPDIR }), ...env },
  });
}
