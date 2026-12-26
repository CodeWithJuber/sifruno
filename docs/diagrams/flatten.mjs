// Turns an SVG exported by Archify into the small, still picture the docs
// use: the brand's colours and typeface, light and dark, and none of the
// viewer's styles, fonts or data. docs/diagrams/README.md says how to run it.
//
//   node docs/diagrams/flatten.mjs EXPORTED.svg OUT.svg "What the picture says"
import { readFileSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright");
const [, , source, target, title] = process.argv;
if (!source || !target || !title) {
  console.error('usage: node docs/diagrams/flatten.mjs EXPORTED.svg OUT.svg "What the picture says"');
  process.exit(2);
}

// Archify's node types, named by what they mean in our pictures: frontend is a
// person or a browser, backend a Sifruno program, security what runs as root
// or decides, database what is kept, cloud a service, messagebus something
// that waits, external what is not ours.
const light = { bg: "#F4F8F7", text: "#142F35", "text-heading": "#142F35", "text-muted": "#52666B", "text-dim": "#52666B", "text-faint": "#52666B", panel: "#FFFFFF", "panel-border": "#D5DEDB", "lane-fill": "#FFFFFF80", "lane-stroke": "#C3CFCC", arrow: "#52666B", "arrow-emphasis": "#087F6F", "arrow-security": "#A3402B", "arrow-dashed": "#52666B", "edge-label": "#40555A", mask: "#FFFFFF" };
const dark = { bg: "#142F35", text: "#FFFFFF", "text-heading": "#FFFFFF", "text-muted": "#BDD0CD", "text-dim": "#BDD0CD", "text-faint": "#BDD0CD", panel: "#1D3B41", "panel-border": "#496168", "lane-fill": "#1D3B4180", "lane-stroke": "#496168", arrow: "#BDD0CD", "arrow-emphasis": "#7FD3BC", "arrow-security": "#F0A48F", "arrow-dashed": "#BDD0CD", "edge-label": "#D8E5E2", mask: "#1D3B41" };
const kinds = {
  frontend: ["#142F35", "#FFFFFF"], backend: ["#087F6F", "#7FD3BC"], database: ["#2F6690", "#9CC7E6"], cloud: ["#8A6212", "#E9C46A"],
  security: ["#A3402B", "#F0A48F"], messagebus: ["#6B4E9B", "#C9B3EE"], external: ["#52666B", "#BDD0CD"],
};
for (const [kind, [l, d]] of Object.entries(kinds)) {
  for (const [theme, stroke, ground] of [[light, l, "#FFFFFF"], [dark, d, "#1D3B41"]]) {
    theme[`${kind}-stroke`] = stroke;
    theme[`${kind}-fill`] = theme[`${kind}-card-fill`] = `color-mix(in srgb, ${stroke} 7%, ${ground})`;
  }
}

const font = "Inter, ui-sans-serif, system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif";
const browser = await chromium.launch({ executablePath: process.env.SIFRUNO_PROOF_CHROME || undefined });
const page = await browser.newPage();
const read = async (scheme, brand) => {
  await page.emulateMedia({ colorScheme: scheme, reducedMotion: "reduce" });
  await page.goto(pathToFileURL(resolve(source)).href);
  return page.evaluate(({ brand, font }) => {
    const root = document.documentElement;
    for (const [name, value] of Object.entries(brand)) root.style.setProperty(`--${name}`, value);
    const style = document.createElementNS("http://www.w3.org/2000/svg", "style");
    style.textContent = `* { animation: none !important; transition: none !important } text, tspan { font-family: ${font} !important }`;
    root.append(style);
    const colour = (value) => {
      if (value === "none" || value.startsWith("url(")) return value;
      const n = value.match(/-?[\d.]+(?:e-?\d+)?/g)?.map(Number);
      if (!n) return value;
      const [r, g, b, a = 1] = value.startsWith("color(") ? [n[0] * 255, n[1] * 255, n[2] * 255, n[3]] : n;
      if (a === 0) return "none";
      const hex = (x) => Math.round(Math.min(255, Math.max(0, x))).toString(16).padStart(2, "0");
      return `#${hex(r)}${hex(g)}${hex(b)}${a < 1 ? hex(a * 255) : ""}`;
    };
    const shape = { rect: ["x", "y", "width", "height"], path: ["d"], line: ["x1", "y1", "x2", "y2"], circle: ["cx", "cy", "r"], ellipse: ["cx", "cy", "rx", "ry"], polygon: ["points"], polyline: ["points"], text: ["x", "y", "dy", "dx"], tspan: ["x", "y", "dy", "dx"], g: [], defs: [], marker: ["id", "viewBox", "refX", "refY", "markerWidth", "markerHeight", "orient", "markerUnits"], clipPath: ["id"], svg: ["x", "y", "width", "height", "viewBox"], use: ["href", "x", "y", "width", "height"], symbol: ["id", "viewBox"] };
    const walk = (node, inDefs) => {
      if (node.nodeType === 3) return node.parentNode.closest("text") ? node.data : null;
      if (node.nodeType !== 1) return null;
      const tag = node.localName;
      if (!(tag in shape)) return null;
      const css = getComputedStyle(node);
      if (!inDefs && (css.display === "none" || css.visibility === "hidden" || Number(css.opacity) === 0)) return null;
      const attributes = {};
      for (const name of shape[tag]) if (node.hasAttribute(name)) attributes[name] = node.getAttribute(name);
      if (node.hasAttribute("transform")) attributes.transform = node.getAttribute("transform");
      const paint = {};
      const drawn = !["g", "defs", "marker", "clipPath", "svg", "symbol", "use"].includes(tag);
      if (tag === "rect" && parseFloat(css.rx) > 0) attributes.rx = parseFloat(css.rx);
      if (drawn) {
        paint.fill = colour(css.fill);
        paint.stroke = colour(css.stroke);
        if (paint.stroke !== "none") {
          paint["stroke-width"] = parseFloat(css.strokeWidth);
          if (css.strokeDasharray !== "none") paint["stroke-dasharray"] = css.strokeDasharray.replaceAll("px", "");
          if (css.strokeLinecap !== "butt") paint["stroke-linecap"] = css.strokeLinecap;
          if (css.strokeLinejoin !== "miter") paint["stroke-linejoin"] = css.strokeLinejoin;
          if (css.strokeOpacity !== "1") paint["stroke-opacity"] = css.strokeOpacity;
        } else delete paint.stroke;
        if (css.fillOpacity !== "1" && paint.fill !== "none") paint["fill-opacity"] = css.fillOpacity;
        for (const end of ["markerStart", "markerEnd"]) {
          const id = css[end].match(/#([^")]+)/)?.[1];
          if (id) attributes[end === "markerStart" ? "marker-start" : "marker-end"] = `url(#${id})`;
        }
      }
      if (tag === "text" || tag === "tspan") {
        paint["font-size"] = `${parseFloat(css.fontSize)}px`;
        paint["font-weight"] = css.fontWeight;
        if (css.textAnchor !== "start") attributes["text-anchor"] = css.textAnchor;
        if (css.dominantBaseline !== "auto") attributes["dominant-baseline"] = css.dominantBaseline;
      }
      if (css.opacity !== "1") paint.opacity = css.opacity;
      const clip = css.clipPath.match(/#([^")]+)/)?.[1];
      if (clip) attributes["clip-path"] = `url(#${clip})`;
      const children = [...node.childNodes].map((child) => walk(child, inDefs || tag === "defs")).filter((child) => child !== null);
      if (tag === "text" && !children.some((child) => typeof child !== "string" || child.trim())) return null;
      if (["g", "defs"].includes(tag) && !children.length) return null;
      return { tag, attributes, paint, children };
    };
    return { size: root.getAttribute("viewBox"), children: [...root.childNodes].map((child) => walk(child, false)).filter((child) => child && typeof child !== "string") };
  }, { brand, font });
};
const [day, night] = [await read("light", light), await read("dark", dark)];
await browser.close();

const escape = (text) => String(text).replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll('"', "&quot;");
const used = new Set(JSON.stringify(day).match(/url\(#[^)]+\)/g)?.map((u) => u.slice(5, -1)));
const classes = new Map();
const nameOf = (paint, other) => {
  const rule = Object.entries(paint).map(([k, v]) => `${k}:${v}`).join(";");
  const darker = Object.entries(other).filter(([k, v]) => paint[k] !== v).map(([k, v]) => `${k}:${v}`).join(";");
  if (!rule) return null;
  const key = `${rule}|${darker}`;
  if (!classes.has(key)) classes.set(key, { name: `s${classes.size.toString(36)}`, rule, darker });
  return classes.get(key).name;
};
const print = (node, twin) => {
  if (typeof node === "string") return escape(node);
  if (node.tag === "marker" && !used.has(node.attributes.id)) return "";
  if (twin?.tag !== node.tag || twin.children.length !== node.children.length) throw new Error(`The light and dark pictures differ at <${node.tag}>`);
  const name = nameOf(node.paint, twin.paint);
  const inner = node.children.map((child, i) => print(child, twin.children[i])).join("");
  if (node.tag === "g" && !Object.keys(node.attributes).length && !name) return inner;
  if (node.tag === "defs" && !inner) return "";
  const attributes = Object.entries(node.attributes).map(([k, v]) => ` ${k}="${escape(v)}"`).join("");
  return `<${node.tag}${name ? ` class="${name}"` : ""}${attributes}${inner ? `>${inner}</${node.tag}>` : "/>"}${["text", "g", "defs"].includes(node.tag) ? "\n" : ""}`;
};
const body = day.children.map((child, i) => print(child, night.children[i])).join("");
const rules = [...classes.values()];
const [, , width, height] = day.size.split(/\s+/);
writeFileSync(target, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${day.size}" width="${width}" height="${height}" role="img" aria-labelledby="t">
<title id="t">${escape(title)}</title>
<style>text{font-family:${font}}
${rules.map((r) => `.${r.name}{${r.rule}}`).join("\n")}
@media (prefers-color-scheme:dark){${rules.filter((r) => r.darker).map((r) => `.${r.name}{${r.darker}}`).join("\n")}}</style>
${body}</svg>
`);
console.log(`${target}: ${(readFileSync(target).length / 1024).toFixed(1)} KB`);
