import { accentColour, logoHoldsName, logoSize, logoSource } from "@/lib/brand";
import { productName } from "@/lib/product";
import { t } from "@/lib/i18n";
import type { ShownBrand } from "@/shell/context";
import { cn } from "cn";

// The name of the link on the logo.
export function homeLabel(): string {
  const name = productName();
  return name ? t("{name} home", { name }) : t("Home");
}

// The logo at the head of the menu and of the sign-in page: Sifruno's, or the
// brand's in its place. The brand's is its picture, with its name beside it
// unless the picture is wide enough to hold the name (logoHoldsName); without
// a picture, its name. In the dark theme the picture stands on white, since a
// logo is drawn for paper. While it is not known whose it is, its place stays
// empty, so Sifruno never shows for a moment.
const sizes = {
  sidebar: { img: "block h-auto w-30", width: 120, height: 34, box: "h-8.5", name: "text-lg" },
  bar: { img: "h-6 w-auto", width: 86, height: 24, box: "h-7", name: "text-base" },
  page: { img: "h-9 w-auto", width: 131, height: 36, box: "h-10", name: "text-2xl" },
} as const;

export function BrandLogo({ brand, dark, size }: { brand: ShownBrand; dark: boolean; size: keyof typeof sizes }) {
  const at = sizes[size];
  if (!brand) return <img className={at.img} src={`/brand/logos/sifruno-logo-${dark ? "on-dark" : "primary"}.svg`} alt="Sifruno" width={at.width} height={at.height} />;
  if (brand === "reading") return <span className={cn("block", at.box)} data-testid="brand-reading" />;
  if (brand === "unknown") return <span className={cn("flex items-center font-semibold", at.box, at.name)} data-testid="brand-unknown">{t("Website panel")}</span>;
  return <BrandMark name={brand.name} logo={brand.logo} dark={dark} box={at.box} nameClass={at.name} />;
}

export function BrandMark({ name, logo, dark, box = "h-8.5", nameClass = "text-lg" }: { name: string; logo: string; dark: boolean; box?: string; nameClass?: string }) {
  const source = logoSource(logo);
  const pixels = logoSize(logo);
  const wordless = !source || !logoHoldsName(logo);
  return <span className="flex max-w-full min-w-0 items-center gap-2" data-testid="brand-logo">
    {source && <span className={cn("flex min-w-0 shrink items-center", box, dark && "rounded-md bg-white p-1")}>
      <img src={source} alt={wordless ? "" : name} width={pixels?.width} height={pixels?.height} className="block h-full w-auto max-w-full min-w-0 object-contain object-left rtl:object-right" />
    </span>}
    {wordless && <bdi translate="no" className={cn("line-clamp-2 min-w-0 leading-tight font-semibold wrap-anywhere", nameClass)}>{name}</bdi>}
  </span>;
}

// The brand's accent: a line along the top edge of the element it is in, which
// is positioned. Only a line, never text, so 3:1 is enough (lib/brand.ts).
export function AccentLine({ brand, className }: { brand: ShownBrand; className?: string }) {
  const colour = typeof brand === "object" ? accentColour(brand.accent) : undefined;
  return colour ? <span aria-hidden="true" className={cn("absolute inset-x-0 top-0 h-1", className)} style={{ backgroundColor: colour }} data-testid="brand-accent" /> : null;
}
