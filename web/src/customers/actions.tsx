import { Fragment, useCallback, useState } from "react";
import type { ReactNode, RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { CircleCheck } from "lucide-react";
import { CustomerPeopleDialog } from "@/account/people";
import { SetupLinkOnce } from "@/components/confirm-identity";
import { LinkOpensNothing } from "@/components/email-setup-link";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { canCloseCustomer, CloseCustomerDialog, CloseNoticeAlert } from "@/customers/CloseCustomer";
import type { CloseNotice } from "@/customers/CloseCustomer";
import { inlineLink } from "@/customers/common";
import type { Change } from "@/customers/common";
import { CustomerWebsitesDialog, JobNotice } from "@/customers/CustomerWebsites";
import type { CustomerWebsitesJob, JobOutcome } from "@/customers/CustomerWebsites";
import { ChangeForm, ProfileForm, SetupLinkView } from "@/customers/forms";
import type { CustomersModel } from "@/customers/model";
import { ResellerForm, ResellerStays } from "@/customers/Resellers";
import { canChangeCustomerWebsites, jobsFor } from "@/lib/customer-websites";
import type { Job } from "@/lib/customer-websites";
import type { CustomerLogin, CustomerSetupLink } from "@/lib/customers-api";
import { useLeaveGuard } from "@/lib/leave-guard";
import { loginWebsites } from "@/lib/people";
import { customersUnder } from "@/lib/resellers";
import { useShell } from "@/shell/context";

// What can be done for a customer login, with the dialogs that ask and the
// lines that say what was done. The Customers list and one customer's page
// both use this, so an action works the same from either.

export type Preset = { website?: string; username?: string };
// "new" and "give" are the list's own jobs: it draws them itself.
export type ListDialog = { view: "new"; preset: Preset } | { view: "give"; website: string; domain: string; customers: readonly CustomerLogin[] };
type DialogState = ListDialog | { view: "change"; change: Change } | { view: "profile"; login: CustomerLogin } | { view: "reseller"; login: CustomerLogin } | { view: "reseller-stays"; login: CustomerLogin } | { view: "link"; link: CustomerSetupLink };

export interface ListJobs {
  open: (next: DialogState) => void;
  close: () => void;
  showLink: (link: CustomerSetupLink) => void;
}

// The route that makes a customer login; the job is offered only to a viewer
// who may use it.
const createRoute = "POST /api/v1/session/customers";
// The route that keeps a login's name and contact email: admins only.
const profileRoute = "POST /api/v1/session/customers/{username}/profile";

// The route that adds a person to a customer: admins only.
const peopleRoute = "POST /api/v1/session/customers/{username}/people";
// The route that makes a customer a reseller: admins only.
const resellerRoute = "POST /api/v1/session/customers/{username}/reseller";

interface Options {
  // A reseller's own customers, not everyone the server hosts.
  mine: boolean;
  // The heading that takes the focus when what opened a dialog is gone.
  home: RefObject<HTMLHeadingElement | null>;
  // The button of the menu a login's actions were chosen from.
  actionsButton: (username: string) => HTMLElement | null;
  // "Show its customers", from a reseller that cannot be removed yet.
  onShowCustomers: (username: string) => void;
  // The list's own dialogs.
  listDialog?: (dialog: ListDialog, jobs: ListJobs) => ReactNode;
  // One customer's page: a removed login takes its menu with it.
  onePage?: boolean;
}

export function useLoginActions(model: CustomersModel, { mine, home, actionsButton, onShowCustomers, listDialog, onePage }: Options) {
  const { list, sites, sitesRead, busy, full, notice } = model;
  const [dialog, setDialog] = useState<DialogState>();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [round, setRound] = useState(0);
  // One customer's page: the login was removed, so its menu is gone. A Cancel
  // gives the focus back to the menu as ever.
  const [removed, setRemoved] = useState(false);
  const open = (next: DialogState) => { setRemoved(false); setDialog(next); setRound((value) => value + 1); setDialogOpen(true); };
  const [emailing, setEmailing] = useState(false);
  const close = () => setDialogOpen(false);
  // Also when the dialog was closed while the answer was on its way: the link
  // is in that answer only.
  const showLink = (link: CustomerSetupLink) => open({ view: "link", link });
  const { viewer } = useShell();
  // An admin who views the panel as a reseller reads its customers; the
  // server refuses a change until the admin is back in its own view.
  const readOnly = mine && Boolean(viewer.session?.view_as);
  const canCreate = mine ? !readOnly : viewer.can(createRoute);
  const canProfile = mine ? !readOnly : viewer.can(profileRoute);
  const canReseller = !viewer.restricted && viewer.can(resellerRoute);
  // Who else signs in for a customer. The dialog reads the login from the
  // list, so a change shows in it as soon as the list was read again.
  const canPeople = !viewer.restricted && viewer.can(peopleRoute);
  const [peopleOf, setPeopleOf] = useState("");
  const [peopleOpen, setPeopleOpen] = useState(false);
  // Suspend or resume all of one customer's websites: an admin's own
  // session only, and only once the websites were read.
  const canJob = canChangeCustomerWebsites(viewer) && sitesRead;
  const [websitesJob, setWebsitesJob] = useState<CustomerWebsitesJob>();
  const [websitesOpen, setWebsitesOpen] = useState(false);
  const [jobOutcome, setJobOutcome] = useState<JobOutcome>();
  const logins = list?.items;
  const jobsOf = useCallback((login: CustomerLogin) => jobsFor(login.username, logins ?? [], model.siteOf), [logins, model.siteOf]);
  const openJob = (job: Job, login: CustomerLogin) => { setJobOutcome(undefined); setWebsitesJob({ job, login }); setWebsitesOpen(true); };
  // Close customer: an admin's own session only, once the websites were read.
  const canClose = canCloseCustomer(viewer) && sitesRead;
  const [closing, setClosing] = useState<CustomerLogin>();
  const [closeOpen, setCloseOpen] = useState(false);
  const [closeNotice, setCloseNotice] = useState<CloseNotice>();
  const underOf = (login: CustomerLogin) => customersUnder(login.username, logins ?? []);
  // A reseller stays while it has customers: closing one would delete its
  // websites and only then be refused, so neither is started.
  const change = (asked: Change) => open(asked.kind === "remove" && underOf(asked.login).length > 0 ? { view: "reseller-stays", login: asked.login } : { view: "change", change: asked });
  const openClose = (login: CustomerLogin) => { if (underOf(login).length > 0) { open({ view: "reseller-stays", login }); return; } setCloseNotice(undefined); setJobOutcome(undefined); setClosing(login); setCloseOpen(true); };
  const closeButton = useCallback(() => closing ? actionsButton(closing.username) ?? home.current : null, [closing, actionsButton, home]);
  // Focus goes back to the row's menu button the job was opened from.
  const rowButton = () => websitesJob?.login ? actionsButton(websitesJob.login.username) : null;
  const openPeople = (login: CustomerLogin) => { setPeopleOf(login.username); setPeopleOpen(true); };
  // The setup link shows once; leaving while it is on screen loses it.
  useLeaveGuard(dialogOpen && dialog?.view === "link", "Leave this page? The setup link is shown only once.");

  // What the row's menu, and View as customer beside it, offer.
  const offered = {
    busy,
    readOnly,
    onViewAs: mine ? undefined : (login: CustomerLogin) => void model.viewAs(login),
    onTurnOn: (login: CustomerLogin) => void model.turnOn(login),
    onChange: change,
    onReseller: canReseller ? (login: CustomerLogin) => open({ view: "reseller", login }) : undefined,
    onProfile: canProfile ? (login: CustomerLogin) => open({ view: "profile", login }) : undefined,
    onPeople: canPeople ? openPeople : undefined,
    jobsOf: canJob ? jobsOf : undefined,
    onJob: openJob,
    onClose: canClose ? openClose : undefined,
  };

  const notices = <>
    {jobOutcome && <JobNotice outcome={jobOutcome} />}
    {closeNotice && <CloseNoticeAlert notice={closeNotice} />}
    {notice && <Alert variant="success" role="status" data-testid="customers-notice">
      <CircleCheck aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">{notice.text}</AlertTitle>
      {notice.unowned > 0 && <AlertDescription><Link to="/websites" search={{ customer: "none" }} className={inlineLink} data-testid="show-no-customer">Show websites with no customer</Link></AlertDescription>}
    </Alert>}
  </>;

  const dialogs = <>
    {/* The link view keeps the dialog open against a stray click outside, and
        a reseller's against Escape too. */}
    <Dialog open={dialogOpen} disablePointerDismissal={dialog?.view === "link"} onOpenChange={(next) => { if (!next && !emailing && !(mine && dialog?.view === "link")) close(); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="customer-dialog" finalFocus={() => dialog?.view === "link" || removed ? home.current ?? true : true}>
        {(dialog?.view === "new" || dialog?.view === "give") && <Fragment key={round}>{listDialog?.(dialog, { open, close, showLink })}</Fragment>}
        {dialog?.view === "change" && <ChangeForm key={round} change={dialog.change} logins={logins ?? []} sites={sites} apply={model.apply} onCancel={close}
          info={loginWebsites(dialog.change.login.websites, model.siteOf)} sitesRead={sitesRead} unowned={model.unownedAfter(dialog.change.login)}
          onDone={(result) => { if ("setup_link" in result) { showLink(result); return; } setRemoved(Boolean(onePage) && dialog.change.kind === "remove"); close(); }} />}
        {dialog?.view === "profile" && <ProfileForm key={round} login={dialog.login} save={model.saveProfile} onDone={close} onCancel={close} />}
        {dialog?.view === "reseller" && list && <ResellerForm key={round} login={dialog.login} under={underOf(dialog.login)} capacity={list.capacity} save={model.saveReseller} onDone={close} onCancel={close} />}
        {dialog?.view === "reseller-stays" && <ResellerStays username={dialog.login.username} under={underOf(dialog.login)} onShow={() => { onShowCustomers(dialog.login.username); close(); }} onClose={close} />}
        {dialog?.view === "link" && mine && <SetupLinkOnce key={round} id="customer" link={dialog.link} admin={false} send={dialog.link.disabled ? <LinkOpensNothing /> : undefined} onDone={close} />}
        {dialog?.view === "link" && !mine && <SetupLinkView key={round} link={dialog.link} onDone={close} emailing={emailing} onEmailing={setEmailing} />}
      </DialogContent>
    </Dialog>
    {canPeople && viewer.session && <CustomerPeopleDialog customer={logins?.find((login) => login.username === peopleOf)} csrf={viewer.session.csrf_token} open={peopleOpen} onOpenChange={setPeopleOpen} onChanged={model.reload} returnFocus={() => actionsButton(peopleOf)} />}
    {canJob && <CustomerWebsitesDialog asked={websitesJob} open={websitesOpen} logins={logins ?? []} siteOf={model.siteOf}
      onOpenChange={(next) => { setWebsitesOpen(next); if (!next && jobOutcome) model.reload(); }} onChanged={model.applySite} onFinished={setJobOutcome} returnFocus={rowButton} />}
    {canClose && <CloseCustomerDialog login={closing} open={closeOpen} logins={logins ?? []} siteOf={model.siteOf}
      onOpenChange={(next) => { setCloseOpen(next); if (!next && closeNotice) model.reload(); }} onFinished={setCloseNotice} returnFocus={closeButton} />}
  </>;

  return { open, close, showLink, offered, notices, dialogs, canCreate, readOnly, full, closeNotice };
}
