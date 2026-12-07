// Regenerates images.json: buffers and what the TypeScript readImageDimensions
// (packages/api/src/services/image-dimensions.ts) says of each, which
// TestReadImageSizeMatchesTypeScript holds the Go reader to. Run from the repo
// root with Node 24:
//   node sites/backend/internal/rpc/user/testdata/gen-images.mjs
import { writeFileSync } from "node:fs";
import { readImageDimensions } from "../../../../../../packages/api/src/services/image-dimensions.ts";

const png = (w, h) => {
  const b = Buffer.alloc(24);
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]).copy(b);
  b.writeUInt32BE(13, 8);
  b.write("IHDR", 12);
  b.writeUInt32BE(w, 16);
  b.writeUInt32BE(h, 20);
  return b;
};
const jpeg = (w, h, marker = 0xc0, pad = 0) => {
  // SOI, optional APP0 padding segment, then a frame header.
  const app = pad ? Buffer.concat([Buffer.from([0xff, 0xe0, pad >> 8, pad & 0xff]), Buffer.alloc(pad - 2, 1)]) : Buffer.alloc(0);
  const sof = Buffer.alloc(11);
  sof.writeUInt16BE(11, 0);
  sof[2] = 8;
  sof.writeUInt16BE(h, 3);
  sof.writeUInt16BE(w, 5);
  sof[7] = 1;
  return Buffer.concat([Buffer.from([0xff, 0xd8]), app, Buffer.from([0xff, marker]), sof]);
};
const webpX = (w, h) => {
  const b = Buffer.alloc(30);
  b.write("RIFF", 0);
  b.writeUInt32LE(22, 4);
  b.write("WEBP", 8);
  b.write("VP8X", 12);
  b.writeUInt32LE(10, 16);
  for (const [at, v] of [[24, w - 1], [27, h - 1]]) {
    b[at] = v & 0xff;
    b[at + 1] = (v >> 8) & 0xff;
    b[at + 2] = (v >> 16) & 0xff;
  }
  return b;
};
const webpL = (w, h) => {
  const b = Buffer.alloc(25);
  b.write("RIFF", 0);
  b.writeUInt32LE(17, 4);
  b.write("WEBP", 8);
  b.write("VP8L", 12);
  b.writeUInt32LE(5, 16);
  b[20] = 0x2f;
  b.writeUInt32LE(((w - 1) & 0x3fff) | (((h - 1) & 0x3fff) << 14), 21);
  return b;
};
const webp8 = (w, h) => {
  const b = Buffer.alloc(30);
  b.write("RIFF", 0);
  b.writeUInt32LE(22, 4);
  b.write("WEBP", 8);
  b.write("VP8 ", 12);
  b.writeUInt32LE(10, 16);
  b[23] = 0x9d;
  b[24] = 0x01;
  b[25] = 0x2a;
  b.writeUInt16LE(w, 26);
  b.writeUInt16LE(h, 28);
  return b;
};

const bases = [
  png(640, 480), png(0, 10), png(10, 0), png(2000, 2001), png(0xffffffff, 1),
  jpeg(32, 16), jpeg(4000, 3000), jpeg(0, 5), jpeg(7, 9, 0xc2), jpeg(7, 9, 0xc4), jpeg(7, 9, 0xcf), jpeg(32, 16, 0xc0, 20), jpeg(5, 6, 0xc1, 300),
  webpX(200, 100), webpX(1, 1), webpX(16384, 16384), webpL(200, 100), webpL(16384, 1), webp8(200, 100), webp8(0, 8),
  Buffer.from("icns"), Buffer.alloc(0), Buffer.alloc(32),
];

let seed = 0x1ae9;
const rand = () => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};

const buffers = [];
for (const base of bases) {
  buffers.push(base);
  // Every truncation.
  for (let n = 0; n < base.length; n++) buffers.push(base.subarray(0, n));
  // Random byte changes, which move the markers, lengths and signatures.
  for (let i = 0; i < 30; i++) {
    const copy = Buffer.from(base);
    for (let k = 1 + Math.floor(rand() * 3); k > 0 && copy.length > 0; k--) copy[Math.floor(rand() * copy.length)] = Math.floor(rand() * 256);
    buffers.push(copy);
  }
}
for (let i = 0; i < 200; i++) buffers.push(Buffer.from(Array.from({ length: Math.floor(rand() * 40) }, () => Math.floor(rand() * 256))));

const seen = new Set();
const out = [];
for (const buf of buffers) {
  const hex = buf.toString("hex");
  if (seen.has(hex)) continue;
  seen.add(hex);
  const d = readImageDimensions(buf);
  out.push({ hex, size: d && { width: d.width, height: d.height } });
}
writeFileSync(new URL("./images.json", import.meta.url), JSON.stringify(out) + "\n");
console.log(out.length, "buffers,", out.filter((o) => o.size).length, "read");
