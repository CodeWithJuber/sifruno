import { useState } from "react";
import type { FormEvent } from "react";
import { ArrowRight, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import type { CustomerLogin } from "@/lib/customers-api";

// Which of its customers a reseller gives the website to that it has just
// made. The next step is Change websites for that customer, with the website
// picked; nothing is changed here.
export function GiveWebsite({ domain, customers, onPick, onNew, onCancel }: {
  domain: string; customers: readonly CustomerLogin[]; onPick: (login: CustomerLogin) => void; onNew?: () => void; onCancel: () => void;
}) {
  const [username, setUsername] = useState(customers[0].username);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const login = customers.find((customer) => customer.username === username);
    if (login) onPick(login);
  };
  return <form noValidate onSubmit={submit} className="grid gap-4" data-testid="give-website-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Give <bdi translate="no">{domain}</bdi> to a customer</DialogTitle>
      <DialogDescription className="text-start">Choose who gets it. You then see all the websites that customer can open, before anything is saved.</DialogDescription>
    </DialogHeader>
    <Field>
      <FieldLabel htmlFor="give-website-customer">Customer</FieldLabel>
      <NativeSelect id="give-website-customer" className="max-w-full" value={username} onChange={(event) => setUsername(event.target.value)} data-testid="give-website-customer">
        {customers.map((customer) => <NativeSelectOption key={customer.username} value={customer.username}>{customer.name ? `${customer.username} (${customer.name})` : customer.username}</NativeSelectOption>)}
      </NativeSelect>
    </Field>
    {onNew && <Button type="button" variant="link" size="sm" className="h-auto w-fit px-0" onClick={onNew} data-testid="give-website-new"><Plus aria-hidden="true" data-icon="inline-start" />Or make a new customer for it</Button>}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel}>Cancel</Button>
      <Button type="submit" data-testid="give-website-next">Next<ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" /></Button>
    </DialogFooter>
  </form>;
}
