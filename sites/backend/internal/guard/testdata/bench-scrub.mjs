// Times the TypeScript scrub on the inputs of BenchmarkScrub, best of 5 like the
// resilience suite's fastestRun. Each input runs in its own process with a one
// minute limit, because the TypeScript scan is quadratic on some of them. Run
// from the repo root with Node 24:
//   node --experimental-strip-types sites/backend/internal/guard/testdata/bench-scrub.mjs
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const src = readFileSync("packages/api/src/trpc.ts", "utf8");
const dir = mkdtempSync(join(tmpdir(), "markup-"));
writeFileSync(join(dir, "markup.ts"), src.slice(src.indexOf("const DANGEROUS_TAGS"), src.indexOf("const isPlainObject")) + "\nexport { hasDangerousMarkup };\n");
const { hasDangerousMarkup } = await import(join(dir, "markup.ts"));

const prose = "Our project, SmartRoute, picks the class where loss<threshold, then retrains: see https://github.com/team/smartroute for the demo. " +
  "It uses vector<int> buffers and a<b comparisons, built with Python, TensorFlow and React. We trained the model on 12,000 labelled examples (Q&A pairs) " +
  "and measured the F1 score at 0.91. Features: live routing, offline mode, and a dashboard. Team: four students from Georgia Tech. ";
const unicode = "Équipe « Ünïcode » ☕ 研究 — projet: décrire a<b et vector<int> avec des emoji 🚀🔥 et des accents éàü. 数据科学 学生 项目: 描述。 ";
const repeatTo = (s, n) => s.repeat(Math.ceil(n / s.length)).slice(0, n);
const MIB12 = 12 << 20, CAP = 100 << 10;
// JS strings are UTF-16: the 12 MiB unicode input is 12 MiB of UTF-8 in Go, so
// cut it at the same number of bytes, not characters.
const utf8Cut = (s, bytes) => { const b = Buffer.from(s.repeat(Math.ceil(bytes / Buffer.byteLength(s))), "utf8").subarray(0, bytes); return b.toString("utf8").replace(/�+$/, ""); };

const inputs = {
  "devpost-12MiB": repeatTo(prose, MIB12),
  "devpost-unicode-12MiB": utf8Cut(unicode, MIB12),
  "plain-12MiB": "b".repeat(MIB12),
  "markup-at-the-end-12MiB": "b".repeat(MIB12) + "<script>",
  "zalgo-5000": "A" + "́".repeat(5000),
  "b-15000": "b".repeat(15000),
  "open-tags-and-a-distant-gt-100KiB": repeatTo("<a", CAP) + ">",
  "open-tags-no-gt-100KiB": repeatTo("<a", CAP),
  "lt-dense-no-gt-100KiB": repeatTo("a<b c<d ", CAP),
  "spaces-after-lt-100KiB": "<" + " ".repeat(CAP) + "x",
};

const only = process.argv[2];
if (!only) {
  for (const name of Object.keys(inputs)) {
    const run = spawnSync(process.execPath, [...process.execArgv, fileURLToPath(import.meta.url), name], { timeout: 60_000, encoding: "utf8" });
    process.stdout.write(run.error ? `${name.padEnd(36)} did not finish in 60 s\n` : run.stdout);
  }
  process.exit(0);
}
const s = inputs[only];
hasDangerousMarkup(s); // warm-up
const runs = [];
for (let i = 0; i < 5; i++) {
  const t = performance.now();
  hasDangerousMarkup(s);
  runs.push(performance.now() - t);
}
runs.sort((a, b) => a - b);
console.log(`${only.padEnd(36)} best ${runs[0].toFixed(3)} ms  median ${runs[2].toFixed(3)} ms`);
