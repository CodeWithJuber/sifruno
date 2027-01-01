import { ExternalLink, UserRound } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import type { WordPressAdmin, WordPressAdminAnswer } from "@/shell/use-wordpress-admin";

// What "WordPress admin" has to ask or say (use-wordpress-admin.tsx): who to
// sign in as, the link when the browser opened no tab, or why it did not work.
export default function WordPressAdminDialog({ answer, open, onOpenChange, onOpen }: { answer: WordPressAdminAnswer; open: boolean; onOpenChange: (open: boolean) => void; onOpen: WordPressAdmin["open"] }) {
  const { site, address } = answer;
  const newTab = <><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span></>;
  const own = <a href={address} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline", size: "sm" })} onClick={() => onOpenChange(false)} data-testid="wordpress-admin-own">WordPress's own sign-in page{newTab}</a>;
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent data-testid="wordpress-admin-dialog" data-kind={answer.kind}>
      <DialogHeader>
        <DialogTitle className="wrap-anywhere">WordPress admin of <bdi translate="no">{site.domain}</bdi></DialogTitle>
        {answer.kind !== "failed" && <DialogDescription>{answer.kind === "choose"
          ? "This website has several WordPress administrators. Choose who to sign in as."
          : <>Your browser did not open a new tab. This link signs in as <bdi translate="no">{answer.login}</bdi> once, within a minute.</>}</DialogDescription>}
      </DialogHeader>
      {answer.kind === "choose" && <>
        <ul role="list" className="flex min-w-0 flex-col gap-2" aria-label="WordPress administrators" data-testid="wordpress-administrators">
          {answer.administrators.map((admin) => <li key={admin.id} className="min-w-0">
            <Button variant="outline" className="h-auto min-h-9 w-full justify-start py-2 text-start whitespace-normal pointer-coarse:min-h-11" onClick={() => onOpen(site, address, admin.id)} data-testid="wordpress-administrator">
              <UserRound data-icon="inline-start" aria-hidden="true" /><bdi translate="no" className="min-w-0 flex-1 wrap-anywhere">{admin.login}</bdi>{newTab}
            </Button>
          </li>)}
        </ul>
        {answer.more && <div className="flex flex-col items-start gap-2 text-muted-foreground" data-testid="wordpress-administrators-more">
          <div>These are the first {answer.administrators.length} by name. For another one, sign in with its WordPress password.</div>
          {own}
        </div>}
      </>}
      {answer.kind === "link" && <a href={answer.url} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "default" })} onClick={() => onOpenChange(false)} data-testid="wordpress-admin-link">Open WordPress admin{newTab}</a>}
      {answer.kind === "failed" && <ProblemAlert problem={answer.problem} testId="wordpress-admin-problem" onRetry={() => onOpen(site, address)} retrying={false}>
        {site.state !== "suspended" && own}
      </ProblemAlert>}
    </DialogContent>
  </Dialog>;
}
