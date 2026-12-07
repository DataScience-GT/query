// Checks packages/contract/trpc-map against the tRPC router and the protos:
// every procedure is mapped once, every map entry names a method that exists,
// and a tRPC query is a NO_SIDE_EFFECTS method while a mutation is not. The
// access interceptor lets `bug_tester` read and refuses writes by that option,
// so a wrong one either lets a tester write or locks them out of a page.
//
//   node tooling/mcp/src/trpc-map-coverage.ts [--verbose]
//
// Exits 1 on any problem. It reads source only and needs no database.
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, relative, resolve } from "node:path";

import { procedures } from "./api.ts";
import { findClose, ROOT, stripComments, walk } from "./source.ts";

const CONTRACT = resolve(ROOT, "packages/contract");

interface Entry {
  file: string;
  service: string;
  method: string;
}

/** rpc name to whether it is NO_SIDE_EFFECTS, per service of one proto file. */
type Protos = Map<string, Map<string, Map<string, boolean>>>;

const lowerFirst = (name: string) => name[0].toLowerCase() + name.slice(1);

/** Every service of every .proto file, keyed by path without `.proto`. */
export function readProtos(dir: string): Protos {
  const protos: Protos = new Map();
  for (const file of walk(dir, (f) => f.endsWith(".proto"))) {
    const key = relative(dir, file).replaceAll("\\", "/").slice(0, -6);
    protos.set(key, services(stripComments(readFileSync(file, "utf8"))));
  }
  return protos;
}

function services(text: string) {
  const out = new Map<string, Map<string, boolean>>();
  for (const service of text.matchAll(/\bservice\s+(\w+)\s*\{/g)) {
    const open = service.index + service[0].length - 1;
    const body = text.slice(open + 1, findClose(text, open));
    const rpcs = new Map<string, boolean>();
    const rpc =
      /\brpc\s+(\w+)\s*\(\s*(?:stream\s+)?[\w.]+\s*\)\s*returns\s*\(\s*(?:stream\s+)?[\w.]+\s*\)\s*([{;])/g;
    for (const match of body.matchAll(rpc)) {
      const open = match.index + match[0].length - 1;
      const options =
        match[2] === "{" ? body.slice(open, findClose(body, open)) : "";
      rpcs.set(
        match[1],
        /\boption\s+idempotency_level\s*=\s*NO_SIDE_EFFECTS\s*;/.test(options),
      );
    }
    out.set(service[1], rpcs);
  }
  return out;
}

/** The map files by name, each a tRPC path to its Connect method. */
export function readMaps(dir: string): Map<string, Record<string, Entry>> {
  const maps = new Map<string, Record<string, Entry>>();
  if (existsSync(dir))
    for (const name of readdirSync(dir).sort())
      if (name.endsWith(".json"))
        maps.set(name, JSON.parse(readFileSync(join(dir, name), "utf8")));
  return maps;
}

interface Procedure {
  path: string;
  type: string;
}

interface Report {
  /** Procedures with exactly one map entry that names a real method. */
  mapped: number;
  queries: number;
  mutations: number;
  /** Mapped procedures whose method has the NO_SIDE_EFFECTS it should. */
  idempotencyOk: number;
  unmapped: string[];
  problems: string[];
}

export function check(
  procs: Procedure[],
  maps: Map<string, Record<string, Entry>>,
  protos: Protos,
): Report {
  const report: Report = {
    mapped: 0,
    queries: procs.filter((p) => p.type === "query").length,
    mutations: procs.filter((p) => p.type === "mutation").length,
    idempotencyOk: 0,
    unmapped: [],
    problems: [],
  };
  const real = new Map(procs.map((p) => [p.path, p]));
  const files = new Map<string, string[]>();
  for (const [file, entries] of maps)
    for (const path of Object.keys(entries))
      files.set(path, [...(files.get(path) ?? []), file]);

  for (const [path, where] of files) {
    if (!real.has(path))
      report.problems.push(
        `stale: "${path}" in ${where[0]} is not a procedure`,
      );
    if (where.length > 1)
      report.problems.push(`duplicate: "${path}" is in ${where.join(" and ")}`);
  }

  const users = new Map<string, string>();
  for (const proc of procs) {
    const where = files.get(proc.path);
    if (!where) {
      report.unmapped.push(proc.path);
      continue;
    }
    if (where.length > 1) continue;
    if (proc.type !== "query" && proc.type !== "mutation") {
      report.problems.push(
        `${proc.path} is a ${proc.type}, which has no Connect form`,
      );
      continue;
    }
    const entry = maps.get(where[0])?.[proc.path];
    const rpcs =
      entry &&
      protos.get(String(entry.file).replace(/_pb$/, ""))?.get(entry.service);
    const rpc =
      rpcs && [...rpcs.keys()].find((n) => lowerFirst(n) === entry.method);
    if (!entry || !rpcs || !rpc) {
      report.problems.push(
        `${proc.path} maps to ${entry?.service}.${entry?.method} in ${entry?.file}, which no proto declares`,
      );
      continue;
    }
    const id = `${entry.service}.${rpc}`;
    const other = users.get(id);
    if (other) {
      report.problems.push(
        `${id} is the method of both "${other}" and "${proc.path}"`,
      );
      continue;
    }
    users.set(id, proc.path);
    report.mapped++;
    const reads = rpcs.get(rpc) === true;
    if (reads === (proc.type === "query")) report.idempotencyOk++;
    else
      report.problems.push(
        proc.type === "query"
          ? `${proc.path} is a tRPC query but ${id} lacks NO_SIDE_EFFECTS`
          : `${proc.path} is a tRPC mutation but ${id} is NO_SIDE_EFFECTS`,
      );
  }
  return report;
}

function format(report: Report, total: number, verbose: boolean): string {
  const lines = [
    `${total} procedures: ${report.queries} queries, ${report.mutations} mutations`,
    `${report.mapped} of ${total} mapped once to a method that exists`,
    `${report.idempotencyOk} of ${report.mapped} mapped methods agree with their tRPC kind (query is NO_SIDE_EFFECTS, mutation is not)`,
  ];
  if (report.unmapped.length) {
    const tops = new Map<string, number>();
    for (const path of report.unmapped) {
      const top = path.split(".")[0];
      tops.set(top, (tops.get(top) ?? 0) + 1);
    }
    lines.push(
      `${report.unmapped.length} unmapped: ${[...tops].map(([t, n]) => `${t} ${n}`).join(", ")}`,
    );
    if (verbose) lines.push(...report.unmapped.map((p) => `  unmapped: ${p}`));
  }
  lines.push(...report.problems.map((p) => `problem: ${p}`));
  return lines.join("\n");
}

if (import.meta.main) {
  const procs = procedures();
  if (!procs.length) throw new Error("No procedures found under appRouter");
  const report = check(
    procs,
    readMaps(join(CONTRACT, "trpc-map")),
    readProtos(join(CONTRACT, "proto")),
  );
  console.log(format(report, procs.length, process.argv.includes("--verbose")));
  process.exitCode = report.unmapped.length || report.problems.length ? 1 : 0;
}
