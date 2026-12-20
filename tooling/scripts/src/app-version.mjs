import { execFileSync } from "child_process";
import { readFileSync } from "fs";
import path from "path";
import { fileURLToPath } from "url";

/**
 * Build version `MAJOR.MINOR.PATCH`. MAJOR and MINOR are set by hand in this
 * package's package.json. PATCH counts merges into main since that version
 * line last changed, so every deploy adds one; every 10 it rolls into MINOR
 * (x.y.9 is followed by x.(y+1).0). App Hosting clones with depth 1, which has no history to
 * count, so a shallow clone is deepened from the public repo first. The
 * release job in CI runs this file too, so the tag and the site agree.
 */
export function appBuild(webDir) {
  const { version } = JSON.parse(
    readFileSync(path.join(webDir, "package.json"), "utf8"),
  );
  const [major, minor] = version.split(".").map(Number);
  const git = (...args) =>
    execFileSync("git", args, {
      cwd: webDir,
      stdio: ["ignore", "pipe", "pipe"],
    })
      .toString()
      .trim();
  let commit = "";
  try {
    commit = git("rev-parse", "--short", "HEAD");
  } catch {
    return { version, commit };
  }
  try {
    if (git("rev-parse", "--is-shallow-repository") === "true") {
      git(
        "fetch",
        "--quiet",
        "--unshallow",
        "https://github.com/DataScience-GT/query.git",
        "HEAD",
      );
    }
    const base = git(
      "log",
      "-1",
      "--format=%H",
      '-G^\\s*"version":',
      "--",
      "package.json",
    );
    const lines = (out) => out.split("\n").filter(Boolean);
    const firstParent = lines(
      git("rev-list", "--first-parent", "HEAD", ...(base ? [`^${base}`] : [])),
    );
    // The version commit reaches main through a dev merge's second parent, and
    // main's own merge commits never flow back into dev, so `^base` alone
    // leaves every earlier main merge in the count. Keep only the merges that
    // contain the version commit.
    const after = base
      ? new Set(lines(git("rev-list", "--ancestry-path", `${base}..HEAD`)))
      : null;
    const merges = after
      ? firstParent.filter((c) => after.has(c)).length
      : firstParent.length;
    return {
      version: `${major}.${minor + Math.floor(merges / 10)}.${merges % 10}`,
      commit,
      counted: true,
    };
  } catch (e) {
    // Loud on purpose: on App Hosting's shallow clone a failed deepen lands
    // here, and the build still passes, so the version would freeze unseen.
    console.warn(
      `[version] could not count merges, reporting ${version}: ${e.stderr?.toString().trim() || e.message}`,
    );
    return { version, commit };
  }
}

// `node app-version.mjs` prints `version=` and `commit=` lines, which CI appends
// to $GITHUB_ENV. With --strict it fails instead of falling back to the bare
// package.json version, so a release is never cut under the wrong number.
if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const root = path.join(path.dirname(process.argv[1]), "../../../apps/web");
  const { version, commit, counted } = appBuild(root);
  if (process.argv.includes("--strict") && !counted) process.exit(1);
  console.log(`version=${version}\ncommit=${commit}`);
}
