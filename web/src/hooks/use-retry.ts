import { useCallback, useRef, useState } from "react";

// "Try again" for a read that an effect makes. The effect lists attempt
// among what it depends on, so retry starts the read once more, and it calls
// settle when the read has an answer or an error. retry's promise ends then:
// a RetryButton or a ProblemAlert given it as onRetry shows that it is
// trying, and a second press starts nothing. The effect leaves the old error
// where it is until then: taking it away first would take the button that
// was just pressed, and the focus with it.
export function useRetry() {
  const [attempt, setAttempt] = useState(0);
  const waiting = useRef<(() => void)[]>([]);
  const retry = useCallback(() => new Promise<void>((done) => {
    waiting.current.push(done);
    setAttempt((value) => value + 1);
  }), []);
  const settle = useCallback(() => { for (const done of waiting.current.splice(0)) done(); }, []);
  return { attempt, retry, settle };
}
