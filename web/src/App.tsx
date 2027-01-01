import { DirectionProvider } from "@base-ui/react/direction-provider";
import { RouterProvider } from "@tanstack/react-router";
import { useDirection } from "@/hooks/use-direction";
import { router } from "@/router";

export type { SiteHandoff } from "@/shell/context";

// Base UI takes the direction from here, not from the page: which arrow key
// goes forward in tabs and radio groups, and where a menu opens and aligns.
export function App() {
  return <DirectionProvider direction={useDirection()}>
    <RouterProvider router={router} />
  </DirectionProvider>;
}
