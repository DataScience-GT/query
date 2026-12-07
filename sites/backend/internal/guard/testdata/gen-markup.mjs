// Regenerates markup.json: strings and what the TypeScript hasDangerousMarkup
// (packages/api/src/trpc.ts) says of each, which TestDangerousMatchesTypeScript
// holds the Go scan to. Run from the repo root with Node 24:
//   node sites/backend/internal/guard/testdata/gen-markup.mjs
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const src = readFileSync("packages/api/src/trpc.ts", "utf8");
const from = src.indexOf("const DANGEROUS_TAGS");
const to = src.indexOf("const isPlainObject");
const dir = mkdtempSync(join(tmpdir(), "markup-"));
writeFileSync(join(dir, "markup.ts"), src.slice(from, to) + "\nexport { hasDangerousMarkup };\n");
const { hasDangerousMarkup } = await import(join(dir, "markup.ts"));

// A small deterministic generator (mulberry32), so the file only changes when the
// TypeScript or the fragments do.
let seed = 0x5eed;
const rand = () => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const pick = (a) => a[Math.floor(rand() * a.length)];

const fragments = [
  "<", "<", "<", ">", ">", "/", " ", " ", "\t", "\n", "\f", "=", ":", "-", "_", "1", "x", "a", "A",
  "script", "SCRIPT", "img", "Img", "svg", "link", "style", "form", "iframe", "textarea", "meta", "base",
  "scripts", "script-x", "script1", "imgs", "javascript:", "JavaScript:", "javascript", "java script:",
  "on", "ON", "onerror", "onClick", "onload", "onboarding", "on1", "on_", "ono", "online", "ononx",
  "click", "load", "=alert(1)", "= x", "href", "div", "span", "p", "b", "vector<int>", "a<b", "loss<threshold",
  "https://example.com", "http:", "mailto:", "e.g.:", "Note:", "x".repeat(33), "on" + "q".repeat(31), "on" + "q".repeat(32),
];

const seen = new Map();
const add = (s) => { if (!seen.has(s)) seen.set(s, hasDangerousMarkup(s)); };

// Cases written by hand: what the TypeScript tests assert, and the edges of the scan.
for (const s of [
  "", "plain", "picks the class where loss<threshold, then retrains vector<int> a<b", "onboarding = great",
  '<script>alert("xss")</script>hello', '<img src="invalid.jpg" onerror="alert(1)">', '<svg onload="alert(1)">',
  "<div/onmouseover=alert(1)>", "<body/onload=alert(1)>", 'javascript:alert("hacked")', '<<SCRIPT>alert("xss");//</SCRIPT>',
  "select a track from the list, then update your project", "< script>", "</ script>", "< / script >", "<scripty>", "<script-x>",
  "<a onclick=x>", "<a onclick =x>", "<a xonclick=x>", "<a _onclick=x>", "<a 1onclick=x>", "<a-onclick=x>", "<a\nonclick\n=\nx>",
  "<a on=x>", "<a on =x>", "<a " + "on" + "q".repeat(32) + "=x>", "<a " + "on" + "q".repeat(31) + "=x>",
  "<a>onclick=x", "<a title='x>' onclick=x>", "<a " + "z".repeat(3000) + " onclick=x", "<a " + "z".repeat(3000) + " onclick=x>",
  "<a " + "z".repeat(2040) + " onclick=x", "<a " + "z".repeat(2060) + " onclick=x",
  "<a<a<a onclick=x>", "<a<a<a onclick=x", "<a><a onclick=x>", "x onclick=x <a>", "<1 onclick=x>", "< a onclick=x>",
  "<a href=javascript:x>", "<a href=JAVASCRIPT:x>", "javascrip:", "javascript :", "java\nscript:", "xjavascript:",
]) add(s);

for (let i = 0; seen.size < 2500 && i < 200000; i++) {
  const n = 1 + Math.floor(rand() * 9);
  let s = "";
  for (let k = 0; k < n; k++) s += pick(fragments);
  // Keep the set balanced: most random strings are safe, so thin them out.
  if (!hasDangerousMarkup(s) && seen.size > 1000 && [...seen.values()].filter(Boolean).length * 2 < seen.size) continue;
  add(s);
}

const out = [...seen].map(([s, dangerous]) => ({ s, dangerous }));
writeFileSync(new URL("./markup.json", import.meta.url), JSON.stringify(out));
console.log(`${out.length} strings, ${out.filter((c) => c.dangerous).length} dangerous`);
