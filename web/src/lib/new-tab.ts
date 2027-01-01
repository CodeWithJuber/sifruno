// A new tab for an address that the panel has to ask its server for first.
// It opens during the click, so that a popup blocker lets it through, and
// shows words until the address is there. It loses its opener at once: the
// page that comes into it cannot reach the panel. Undefined when the browser
// opened none.
export function openWaitingTab(words: string): Window | undefined {
  const tab = window.open("", "_blank");
  if (!tab) return undefined;
  tab.opener = null;
  try { tab.document.title = words; tab.document.body.textContent = words; } catch { tab.blur(); /* Closed at once; whoever uses it looks again. */ }
  return tab;
}
