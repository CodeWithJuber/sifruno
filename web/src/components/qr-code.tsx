import { useMemo, useState } from "react";
import { Disclosure } from "@/components/disclosure";
import { Button, buttonVariants } from "@/components/ui/button";
import { groupedSecret } from "@/lib/auth-api";
import type { SetupSecret } from "@/lib/auth-api";
import { encodeQr, qrPath, QrTooLong } from "@/lib/qr";
import type { QrCode } from "@/lib/qr";

// The authenticator app's otpauth:// link as a QR code, drawn here from the
// link alone (lib/qr.ts). The link holds the secret, so nothing is fetched
// or stored for it. Black on white with a four-module quiet zone in both
// themes, as scanners expect. The key and the link stay beside it for an
// app or a person that cannot scan.
export function AuthenticatorQr({ uri, username, testId }: { uri: string; username: string; testId: string }) {
  const code = useMemo((): QrCode | undefined => {
    try { return encodeQr(uri); }
    catch (error) {
      // A link too long for any QR code: the key below still works.
      if (error instanceof QrTooLong) return undefined;
      throw error;
    }
  }, [uri]);
  if (!code) return null;
  const side = code.size + 8;
  return <figure className="m-0 flex shrink-0 flex-col items-center gap-2" data-testid={testId} data-version={code.version}>
    <svg role="img" aria-label={`QR code that adds ${username} to an authenticator app`} viewBox={`0 0 ${side} ${side}`} shapeRendering="crispEdges"
      className="size-36 rounded-lg border border-border sm:size-44">
      <rect width={side} height={side} fill="#fff" />
      <path d={qrPath(code)} fill="#000" />
    </svg>
    <figcaption className="text-xs text-muted-foreground">Scan it with the app</figcaption>
  </figure>;
}

// The authenticator key for a person who cannot scan: behind a press, with
// Copy and a status beside it.
function KeyDisclosure({ entry, username, testId }: { entry: SetupSecret; username: string; testId: string }) {
  const [copied, setCopied] = useState("");
  const copyKey = async () => {
    try { await navigator.clipboard.writeText(entry.secret); setCopied("Copied"); }
    catch { setCopied("Copy failed. Select the key and copy it with the keyboard."); }
  };
  return <Disclosure label="Cannot scan? Type the key">
    <span className="text-xs">Key for <bdi translate="no">{username}</bdi></span>
    <code dir="ltr" className="block font-mono text-base tracking-wider break-all text-foreground" translate="no" data-testid={testId}>{groupedSecret(entry.secret)}</code>
    <span className="flex flex-wrap items-center gap-2">
      <Button type="button" variant="outline" size="sm" onClick={() => void copyKey()}>Copy key</Button>
      <span role="status" className="text-xs">{copied}</span>
    </span>
  </Disclosure>;
}

// The new entry for an authenticator app, the same at both setups and on
// Account: the QR code to scan, the link that opens the app on this device
// (on a phone it is the way in), and the key for typing.
export function AddToApp({ entry, username, qrTestId, keyTestId }: { entry: SetupSecret; username: string; qrTestId: string; keyTestId: string }) {
  return <div className="flex flex-col gap-3">
    <div className="flex flex-wrap items-center gap-4">
      <AuthenticatorQr uri={entry.otpauth_uri} username={username} testId={qrTestId} />
      {/* Sized by its button, so it goes under the code when both do not fit. */}
      <div className="flex grow flex-col items-start gap-2">
        <span className="text-sm text-muted-foreground">On this phone?</span>
        <a className={buttonVariants({ variant: "outline" })} href={entry.otpauth_uri}>Open in authenticator app</a>
      </div>
    </div>
    <span className="text-sm text-muted-foreground">Shown only now. Do not share or photograph it.</span>
    <KeyDisclosure entry={entry} username={username} testId={keyTestId} />
  </div>;
}
