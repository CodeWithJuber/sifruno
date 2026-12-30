# Sifruno visual direction

User direction: innovation, imagination and a real brand feel, with no fancy decoration.

Approved identity: original V3 Sifruno Display logo lettering. The user explicitly selected V3 on 2026-10-04. Use the same S, matching stems, circular counters and repeated angled endings. Sifr is teal, uno is ink; reverse with mint/white on dark. Inter stays the interface font. Initial Inter-derived directions remain archived. No gradients, glow, ornamental patterns or decorative animation.

Product surfaces use neutral white/slate palettes, thin borders and modest 8px corners, a compact sidebar, readable figures and dense rows. How a screen is laid out (one primary button, one level of boxes, short text, one fold-out) is in the design system. The design system is shadcn/ui on Base UI with Tailwind 4, alone, which ends the earlier mix of Astryx, shadcn and hand-written CSS. The panel shell (sidebar, a top bar on phones, search, page URLs) and every screen inside it are shadcn/ui; the Astryx components were removed in November 2026. The original square editorial brand preview remains a separate asset browser. The earlier dashboard concept is `assets/design/sifruno-dashboard-concept.png`.

The panel's scale and components are in [docs/design-system.md](docs/design-system.md): colour roles and status tones with their light and dark values, three corner levels (none, 8px, full), three elevations (none, raised, overlay), Inter at 12, 14, 16, 18 and 24px, the 4px spacing steps, one focus outline, and each component's variants with when to use them. `web/src/index.css` holds those tokens, `web/src/components/ui` the components, and `forge uicheck design` checks a screen against them. A screen composes these: it adds layout, never its own colours, corners, shadows or sizes.

The brand guide in `docs/brand-guidelines.md` defines the identity. `assets/design-tokens.json` holds the exact values; `assets/design-tokens.css` exposes them to applications. In the source repository, logo and icon exports are reproducible with `npm run brand:build`. The downloadable ZIP contains ready-to-use assets, not the build toolchain.

Preview acceptance: all assets resolve locally; no horizontal overflow at 390px or 1440px; usable keyboard focus; light and dark logo variants; readable mark at 16px and 32px; at least 4.5:1 contrast for normal text. Preview interactions select a theme, copy colors and download real files. Branding does not claim cPanel compatibility.
