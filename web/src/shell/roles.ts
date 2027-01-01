import type { MenuRole } from "./pages";

// A sentence kept as data; it is translated where it is drawn (lib/i18n.ts).
const msg = <Text extends string>(text: Text): Text => text;

// What the panel calls each role where a person reads it: a chip in the
// header and sidebar says who is signed in, so an admin never mistakes its
// own screens for a customer's (WHM and cPanel are two panels; here it is
// one panel with these roles). An admin viewing the panel as a customer sees
// "Customer", with the viewing-as bar that names whose view it is.
export const roleLabel: Record<MenuRole, string> = {
  admin: msg("Server admin"),
  customer: msg("Customer"),
  reseller: msg("Reseller"),
};

// One line under the chip: what this role looks after.
export const roleScope: Record<MenuRole, string> = {
  admin: msg("Every website, customer and service on this server"),
  customer: msg("Your websites on this server"),
  reseller: msg("Your websites on this server, and your customers"),
};
