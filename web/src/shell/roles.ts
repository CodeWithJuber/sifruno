import type { MenuRole } from "./pages";

// What the panel calls each role where a person reads it: a chip in the
// header and sidebar says who is signed in, so an admin never mistakes its
// own screens for a customer's (WHM and cPanel are two panels; here it is
// one panel with these roles). An admin viewing the panel as a customer sees
// "Customer", with the viewing-as bar that names whose view it is.
export const roleLabel: Record<MenuRole, string> = {
  admin: "Server admin",
  customer: "Customer",
  reseller: "Reseller",
};

// One line under the chip: what this role looks after.
export const roleScope: Record<MenuRole, string> = {
  admin: "Every website, customer and service on this server",
  customer: "Your websites on this server",
  reseller: "Your websites on this server, and your customers",
};
