// Regenerates urls.json: strings and what `new URL(s)` makes of each, which
// TestURLProtocolMatchesNode holds jstext.URLProtocol to. Run from the repo root
// with Node 24:
//   node sites/backend/internal/jstext/testdata/gen-urls.mjs
import { writeFileSync } from "node:fs";

const typed = [
  "https://example.com", "http://example.com/a?b=c#d", "HTTP://EXAMPLE.COM", "https://example.com:8080/x",
  "https://user:pass@example.com", "https://user@example.com", "https://@example.com", "https://user:pass@",
  "http:example.com", "http:/example.com", "http:\\\\example.com", "https:///example.com", "https:",
  "http://", "http://:80", "http://example.com:", "http://example.com:99999", "http://example.com:80a",
  "http://example.com:0080", "http://exa mple.com", "http://exa%20mple.com", "http://exa%41mple.com", "http://exa%25mple.com",
  "http://exa%zzmple.com", "http://a.b.c.d", "http://1.2.3.4", "http://1.2.3", "http://1.2", "http://1", "http://256.1.1.1",
  "http://1.2.3.4.5", "http://1.2.3.256", "http://0x7f.1", "http://0x", "http://0xg", "http://017.1", "http://09.1",
  "http://4294967295", "http://4294967296", "http://example.123", "http://123.example", "http://1.2.3.4.", "http://example.com.",
  "http://[::1]", "http://[::1]:80", "http://[1:2:3:4:5:6:7:8]/", "http://[::1", "http://::1]", "http://[g::1]", "http://[]",
  "http://ex<ample.com", "http://ex>ample.com", "http://ex|ample.com", "http://ex^ample.com", "http://ex\\ample.com/x",
  "http://münchen.de", "http://日本語.jp", "http://exa\tmple.com", "http://exa\nmple.com", " https://example.com ", "\u0001https://example.com",
  "\u00a0https://example.com", "https://example.com\u0000", "https://example.com/\u0000", "ftp://files.example.com", "ws://a.b", "wss://a.b",
  "file:///etc/passwd", "file://host/share", "file:/x", "file:x", "FILE:///x",
  "javascript:alert(1)", "JavaScript:alert(1)", "java\nscript:alert(1)", "java\tscript:alert(1)", "\u0001javascript:alert(1)", " javascript:alert(1)",
  "javascript://comment%0aalert(1)", "javascript:", "data:text/html,<b>", "data:image/png;base64,AAAA", "vbscript:msgbox(1)",
  "mailto:a@b.co", "tel:+15551234", "urn:isbn:1", "about:blank", "blob:https://example.com/uuid", "x:", "x:y", "x://", "x://h", "x://h:1",
  "x://h:99999", "x://:80", "x://u@", "x://u@h", "x://ex ample", "x://ex%20ample", "x://ex<ample", "x://[::1]", "x://h/p?q#f", "a+b-c.d:e",
  "+x:y", "1x:y", "-x:y", "x_y:z", "é:x", ":x", "x", "example.com", "www.example.com", "//example.com", "/path", "?q", "#f", "", " ", "   ", "http", "http//example.com",
  "http://example.com/\u0001", "http://example.com\u007f", "http://exa\u007fmple.com", "http://exa\u0001mple.com", "https://example.com/path with space",
  "https://example.com/ü", "tel:", "sms:+1", "git@github.com:org/repo.git", "https://github.com/org/repo", "https://linkedin.com/in/someone",
  "https://x.y/%zz", "https://x.y/%", "https://x.y#%", "ssh://git@host:22/repo", "ldap://[::1]/c", "gopher://h", "chrome://settings",
];

let seed = 0x7a11;
const rand = () => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
};
const pick = (a) => a[Math.floor(rand() * a.length)];
const parts = ["http", "https", "ftp", "x", "file", "javascript", "data", ":", ":", "//", "//", "/", "\\", "@", "@", "u", "pw", "host", "h.co", "example.com", "1", "0x1", "256", "99999", "65535", ".", ".", "[", "]", "::1", "%41", "%zz", "%", " ", "\t", "\n", "?", "#", "<", "|", "ü", "-"];
const generated = [];
for (let i = 0; i < 1500; i++) {
  let s = "";
  for (let n = 1 + Math.floor(rand() * 7); n > 0; n--) s += pick(parts);
  generated.push(s);
}

// Mostly well-formed strings with one part bent, so the parse side is covered too.
const schemes = ["http", "https", "HTTP", "ws", "ftp", "file", "x", "javascript", "data", "mailto"];
const seps = [":", "://", ":/", ":///", ":\\\\", "://\\", "://", "://"];
const users = ["", "", "", "u@", "u:p@", "@", ":@", "u:@"];
const hosts = ["example.com", "a.b.c", "EXAMPLE.com", "1.2.3.4", "0x7f.0.0.1", "1.2.3.4.5", "256.0.0.1", "1", "[::1]", "[1::2]", "[::1", "", "a b", "a%20b", "a%41", "a|b", "a<b", "ü.de", "-a.b", "a_b.c", "xn--nxasmq6b.com", "a..b", ".a", "a.", "999999999999"];
const ports = ["", "", "", ":", ":80", ":0", ":65535", ":65536", ":8a", ":-1", ":080"];
const tails = ["", "", "/", "/a/b", "?q=1", "#f", "/a b", "/%zz", "\\a"];
for (let i = 0; i < 2500; i++) {
  generated.push(pick(schemes) + pick(seps) + pick(users) + pick(hosts) + pick(ports) + pick(tails));
}

const out = [...new Set([...typed, ...generated])].map((input) => {
  try {
    return { input, protocol: new URL(input).protocol };
  } catch {
    return { input, protocol: null };
  }
});
writeFileSync(new URL("./urls.json", import.meta.url), JSON.stringify(out, null, 1) + "\n");
console.log(out.length, "strings,", out.filter((o) => o.protocol).length, "parse");
