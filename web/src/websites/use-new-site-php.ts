import { useEffect } from "react";
import { getPhpStatus } from "@/lib/wordpress-api";
import { useRead } from "./state";

// New website's PHP status: read when the form opens and on the header's
// refresh, and again while an install runs, so a version being installed
// becomes a plain choice when it is done. A failed read is not shown as a
// problem: the form still works with the full list.

const installingPollMs = 10_000;

export function useNewSitePhp() {
  const { data, problem, retry } = useRead(undefined, (signal) => getPhpStatus({ signal }), "The installed PHP versions could not be read.");
  useEffect(() => {
    if (!data?.installing) return;
    const timer = window.setTimeout(retry, installingPollMs);
    return () => window.clearTimeout(timer);
  }, [data, retry]);
  return { status: data, checkFailed: !data && Boolean(problem) };
}
