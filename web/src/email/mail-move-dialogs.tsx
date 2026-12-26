import { useState } from "react";
import { address, checkPassword, checkSize, sizeFields } from "@/lib/website-email-api";
import type { Choice, OldMailbox } from "@/lib/mail-move";
import { Shell } from "./dialogs";
import { PasswordField, SizeField, sizeOf } from "./parts";

// The two things a person can say about one mailbox of the old server
// before it is made here. Neither sends anything: the choice goes with the
// others, when they press the card's button.

interface Common { box: OldMailbox; domain: string; choice: Choice; onClose: () => void }

export function MovedSizeDialog({ box, domain, choice, onClose, onSave }: Common & { onSave: (mb: number) => void }) {
  const [size, setSize] = useState(() => sizeFields(choice.size_mb));
  const [error, setError] = useState<string>();
  const submit = () => {
    const checked = checkSize(size.value, size.unit);
    if ("problem" in checked) setError(checked.problem); else onSave(checked.mb);
  };
  return <Shell title={<>Size of <bdi translate="no">{address(box.name, domain)}</bdi> here</>}
    description={`On the old server it holds ${sizeOf(box.used_bytes / (1024 * 1024))} and ${box.quota_bytes === 0 ? "has no limit" : `may hold ${sizeOf(box.quota_bytes / (1024 * 1024))}`}.`}
    busy={false} onClose={onClose} onSubmit={submit} confirm="Use this size" busyLabel="" testId="moved-size-dialog">
    <SizeField id="mailbox-size" label="Size" value={size.value} unit={size.unit} onChange={(value, unit) => { setSize({ value, unit }); setError(undefined); }} error={error} />
  </Shell>;
}

export function MovedPasswordDialog({ box, domain, choice, onClose, onSave }: Common & { onSave: (password: string) => void }) {
  const [password, setPassword] = useState(choice.password);
  const [error, setError] = useState<string>();
  const submit = () => { const wrong = checkPassword(password); setError(wrong); if (!wrong) onSave(password); };
  return <Shell title={<>New password for <bdi translate="no">{address(box.name, domain)}</bdi></>}
    description="The mailbox here gets this password when you bring it. On the old server nothing changes."
    busy={false} onClose={onClose} onSubmit={submit} confirm="Use this password" busyLabel="" testId="moved-password-dialog">
    <PasswordField value={password} onChange={(typed) => { setPassword(typed); setError(undefined); }} error={error} />
  </Shell>;
}
