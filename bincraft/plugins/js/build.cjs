// This file is part of bincraft.
//
// Copyright 2026 Canonical Ltd.
//
// This program is free software: you can redistribute it and/or modify it
// under the terms of the GNU General Public License version 3, as
// published by the Free Software Foundation.
//
// This program is distributed in the hope that it will be useful, but WITHOUT
// ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
// SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
// See the GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License along
// with this program.  If not, see <http://www.gnu.org/licenses/>.

// Build helper of the Bincraft JS plugin.
//
// The plugin feeds this file to `node -` from the directory of the package
// and names the steps to run as arguments:
//
//   link     point node_modules/<dependency> at the dependencies found in the
//            build root, and write launchers for their commands
//   build    run the `build` script of the package
//   install  select the files upstream would publish, check that the declared
//            entry points are among them, and lay them out in the bin
//   list     print the files `install` would select
//
// An option `--ignore-entry-point=<target>` names an entry point that may be
// missing, written as it is in package.json.
//
// It needs Node 18.3 or later. The plugin checks the version before it runs
// this file: a check made here would not run on the Node of Ubuntu 22.04,
// which is Node 12 and cannot parse this file.
//
// A build root made of slices has Bash and Node, and neither coreutils nor
// npm. So this file runs no external tool and loads no library: the rules
// that npm uses to select the published files are implemented below.
"use strict";

const fs = require("node:fs");
const path = require("node:path");
const { parseArgs } = require("node:util");
const { spawnSync } = require("node:child_process");

// Where every npm package is installed, in the bin and in the build root.
const NODEJS_DIR = "/usr/share/nodejs";
// Where the js-npm-deps plugin stages its tree, relative to the stage directory.
const NPM_DEPS_DIR = "js-npm-deps";
// What the commands of a bin may run under: the name of each interpreter, and
// its path in the root that the bin is installed to. Each one must be in
// _INTERPRETER_ESSENTIALS in js_plugin.py, which names the slice it comes from.
const COMMAND_INTERPRETERS = { node: "/usr/bin/node", sh: "/bin/sh", bash: "/bin/bash" };
// The shell of a command whose wrapper needs one.
const COMMAND_SHELL = "/bin/sh";
// The shell of the build: the one Craft Parts runs the build with, so it
// exists wherever this script runs.
const BUILD_SHELL = "/bin/bash";

// The names of packages that the script accepts. Keep in sync with _NAME_RE in
// js_plugin.py, which keeps any other name of a dependency out of the slices.
const NAME_RE = /^(?:@[A-Za-z0-9_-][A-Za-z0-9._-]*\/)?[A-Za-z0-9_-][A-Za-z0-9._-]*$/;
const COMMAND_RE = /^[A-Za-z0-9_-][A-Za-z0-9._-]*$/;
// A word of a `#!` line that means the same to the kernel, to `env -S` and to
// a shell: nothing in it is quoted, escaped or expanded.
const SHEBANG_WORD_RE = /^[A-Za-z0-9._/=+:,@%-]+$/;

// Top-level files that move to /usr/share/doc/<bin>. The legal ones are the
// names npm always publishes, plus the notices that belong in the copyright
// slice.
const LEGAL_RE = /^(?:licen[sc]e|copying|notice|thirdpartynotices)/i;
const LICENCE_RE = /^(?:licen[sc]e|copying)/i;
const DOC_RE = /^(?:readme|changelog)/i;

function fail(message) {
  console.error(`js plugin: ${message}`);
  process.exit(1);
}

function info(message) {
  console.error(`js plugin: ${message}`);
}

function isFile(file) {
  try {
    return fs.statSync(file).isFile();
  } catch {
    return false;
  }
}

function readJson(file) {
  try {
    return JSON.parse(fs.readFileSync(file, "utf8"));
  } catch (error) {
    return fail(`cannot read ${file}: ${error.message}`);
  }
}

function isObject(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// ---------------------------------------------------------------------------
// Names

// The name of the bin slice that provides an npm package, as far as it can be
// guessed from the package name. Keep in sync with _get_slice_reference() in
// js_plugin.py.
function guessSlice(name) {
  const sanitise = (value) =>
    value
      .replace(/^@+/, "")
      .replace(/[/_]/g, "-")
      .toLowerCase()
      .replace(/[^a-z0-9-]/g, "")
      .replace(/-{2,}/g, "-")
      .replace(/^-+|-+$/g, "");
  if (name.startsWith("@types/")) {
    return `bin-ts-types-${sanitise(name.slice("@types/".length))}_types`;
  }
  return `bin-js-${sanitise(name)}_libs`;
}

// The package a dependency resolves to. For an alias such as
// "my-alias": "npm:real-pkg@^1.0", that is the real package.
function dependencyTarget(name, spec) {
  if (typeof spec !== "string" || !spec.startsWith("npm:")) {
    return name;
  }
  const aliased = spec.slice("npm:".length);
  const at = aliased.lastIndexOf("@");
  return at > 0 ? aliased.slice(0, at) : aliased;
}

// The commands of a package: a map of command name to the script it runs,
// relative to the package. Mirrors npm-normalize-package-bin.
function packageCommands(pkg) {
  let bin = pkg.bin;
  if (typeof bin === "string") {
    bin = typeof pkg.name === "string" ? { [pkg.name]: bin } : {};
  }
  const commands = {};
  if (!isObject(bin)) {
    return commands;
  }
  for (const [key, value] of Object.entries(bin)) {
    const command = path.posix.basename(key.replace(/\\|:/g, "/"));
    if (typeof value !== "string" || !command) {
      continue;
    }
    const target = path.posix.join("/", value.replace(/\\/g, "/")).slice(1);
    if (target) {
      commands[command] = target;
    }
  }
  return commands;
}

// ---------------------------------------------------------------------------
// Glob matching
//
// npm selects files with gitignore-style rules, matched by minimatch with the
// options {matchBase, dot, nocase, flipNegate}. This is the part of minimatch
// those rules need: braces, *, ?, **, character classes and extglobs. The
// patterns of `workspaces` are matched with it too, with other options.

const GLOBSTAR = Symbol("**");

function escapeRegExp(text) {
  return text.replace(/[-[\]{}()*+?.,\\^$|#\s]/g, "\\$&");
}

// Index of the character that closes the bracket opened at `start`.
function closingIndex(text, start, open, close) {
  let depth = 0;
  for (let i = start; i < text.length; i++) {
    if (text[i] === "\\") {
      i++;
    } else if (text[i] === open) {
      depth++;
    } else if (text[i] === close && --depth === 0) {
      return i;
    }
  }
  return -1;
}

// Split on a separator that is not inside braces or parentheses.
function splitTopLevel(text, separator) {
  const parts = [];
  let depth = 0;
  let current = "";
  for (let i = 0; i < text.length; i++) {
    const char = text[i];
    if (char === "\\") {
      current += char + (text[++i] ?? "");
    } else if (char === separator && depth === 0) {
      parts.push(current);
      current = "";
    } else {
      if (char === "{" || char === "(") {
        depth++;
      } else if (char === "}" || char === ")") {
        depth--;
      }
      current += char;
    }
  }
  parts.push(current);
  return parts;
}

function expandBraces(pattern) {
  const open = pattern.indexOf("{");
  if (open === -1) {
    return [pattern];
  }
  const before = pattern.slice(0, open);
  const close = closingIndex(pattern, open, "{", "}");
  if (close === -1 || before.endsWith("$")) {
    return expandBraces(pattern.slice(open + 1)).map((rest) => `${before}{${rest}`);
  }
  const body = pattern.slice(open + 1, close);
  const after = expandBraces(pattern.slice(close + 1));
  let options = splitTopLevel(body, ",");
  if (options.length > 1) {
    options = options.flatMap(expandBraces);
  } else {
    const range = /^(-?\d+)\.\.(-?\d+)$/.exec(body);
    if (range) {
      const [from, to] = [Number(range[1]), Number(range[2])];
      const step = from <= to ? 1 : -1;
      options = [];
      for (let n = from; n !== to + step; n += step) {
        options.push(String(n));
      }
    } else {
      // Not a list: the braces are literal.
      options = expandBraces(body).map((inner) => `{${inner}}`);
    }
  }
  return options.flatMap((option) => after.map((rest) => before + option + rest));
}

// Parse the character class that starts at `start`. Returns its regular
// expression source and the index after it, or null if it is not closed.
function parseClass(glob, start) {
  let i = start + 1;
  let negated = false;
  if (glob[i] === "!" || glob[i] === "^") {
    negated = true;
    i++;
  }
  const first = i;
  let body = "";
  for (; i < glob.length; i++) {
    let char = glob[i];
    if (char === "]" && i > first) {
      return { source: `[${negated ? "^" : ""}${body}]`, end: i + 1 };
    }
    if (char === "\\" && i + 1 < glob.length) {
      char = glob[++i];
      body += /[A-Za-z0-9]/.test(char) ? char : `\\${char}`;
    } else {
      body += /[\\\][^]/.test(char) ? `\\${char}` : char;
    }
  }
  return null;
}

// Regular expression source for one path segment of a glob.
function segmentSource(glob) {
  let source = "";
  for (let i = 0; i < glob.length; ) {
    const char = glob[i];
    if (char === "\\" && i + 1 < glob.length) {
      source += escapeRegExp(glob[i + 1]);
      i += 2;
    } else if ("?*+@!".includes(char) && glob[i + 1] === "(") {
      const close = closingIndex(glob, i + 1, "(", ")");
      if (close === -1) {
        source += escapeRegExp(char);
        i++;
        continue;
      }
      const group = splitTopLevel(glob.slice(i + 2, close), "|")
        .map(segmentSource)
        .join("|");
      if (char === "!") {
        const rest = segmentSource(glob.slice(close + 1));
        return `${source}(?:(?!(?:${group})${rest}$)[^/]*?)${rest}`;
      }
      source += `(?:${group})${char === "@" ? "" : char}`;
      i = close + 1;
    } else if (char === "*") {
      while (glob[i] === "*") {
        i++;
      }
      source += "[^/]*?";
    } else if (char === "?") {
      source += "[^/]";
      i++;
    } else {
      const charClass = char === "[" ? parseClass(glob, i) : null;
      source += charClass ? charClass.source : escapeRegExp(char);
      i = charClass ? charClass.end : i + 1;
    }
  }
  return source;
}

function compileSegment(glob, options) {
  if (glob === "**") {
    return GLOBSTAR;
  }
  // A lone star does not match an empty segment, which is what a leading or
  // trailing slash leaves behind.
  let source = glob === "*" ? "[^/]+?" : segmentSource(glob);
  // Without `dot`, a name that starts with a dot only matches a glob that
  // starts with one too.
  if (!options.dot && !/^\\?\./.test(glob)) {
    source = `(?!\\.)${source}`;
  }
  try {
    return new RegExp(`^${source}$`, options.nocase ? "i" : "");
  } catch {
    return null;
  }
}

function matchSegments(file, pattern, partial, dot, fi = 0, pi = 0) {
  const fl = file.length;
  const pl = pattern.length;
  // A segment that ** does not reach into.
  const hidden = (part) => part === "." || part === ".." || (!dot && part.startsWith("."));
  for (; fi < fl && pi < pl; fi++, pi++) {
    const segment = pattern[pi];
    if (segment === GLOBSTAR) {
      if (pi + 1 === pl) {
        return !file.slice(fi).some(hidden);
      }
      let from = fi;
      while (from < fl) {
        if (matchSegments(file, pattern, partial, dot, from, pi + 1)) {
          return true;
        }
        if (hidden(file[from])) {
          break;
        }
        from++;
      }
      return partial && from === fl;
    }
    if (!segment.test(file[fi])) {
      return false;
    }
  }
  if (fi === fl && pi === pl) {
    return true;
  }
  if (fi === fl) {
    // Out of path with pattern left: fine when matching a directory that the
    // pattern may reach into.
    return partial;
  }
  // Out of pattern with path left: only a trailing slash may remain.
  return fi === fl - 1 && file[fi] === "";
}

// The options of a rule of an ignore file or of `files`: a pattern without a
// slash matches a name at any depth, a wildcard matches a name that starts
// with a dot, and the case does not count.
const RULE_OPTIONS = { matchBase: true, dot: true, nocase: true };

class Rule {
  constructor(line, options = RULE_OPTIONS) {
    this.options = options;
    let start = 0;
    while (line[start] === "!") {
      start++;
    }
    this.negate = start % 2 === 1;
    const pattern = line.slice(start);
    this.empty = pattern === "";
    this.globParts = [...new Set(expandBraces(pattern))].map((glob) => {
      const parts = [];
      for (const part of glob.split(/\/+/)) {
        const previous = parts[parts.length - 1];
        if (part === "**" && previous === "**") {
          continue;
        }
        if (part === ".." && previous && ![".", "..", "**"].includes(previous)) {
          parts.pop();
          continue;
        }
        parts.push(part);
      }
      return parts.length ? parts : [""];
    });
    this.set = this.globParts
      .map((parts) => parts.map((part) => compileSegment(part, options)))
      .filter((parts) => !parts.includes(null));
  }

  // Whether the rule's pattern matches, whatever its negation.
  match(file, partial = false) {
    if (this.empty) {
      return file === "";
    }
    if (file === "/" && partial) {
      return true;
    }
    const parts = file.split(/\/+/);
    const basename = parts.filter(Boolean).pop() ?? "";
    return this.set.some((pattern) =>
      // With `matchBase`, a pattern without a slash matches the last segment
      // at any depth.
      matchSegments(
        this.options.matchBase && pattern.length === 1 ? [basename] : parts,
        pattern,
        partial,
        this.options.dot,
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// File selection
//
// A port of npm-packlist 10 and of the ignore-walk it builds on, without
// bundled dependencies. Rule sets apply in the order of `ignoreFiles`, and a
// later rule overrides an earlier one.

const DEFAULT_RULES = "default rules";
const STRICT_RULES = "strict rules";

const DEFAULT_IGNORES = [
  ".npmignore",
  ".gitignore",
  "**/.git",
  "**/.svn",
  "**/.hg",
  "**/CVS",
  "**/.git/**",
  "**/.svn/**",
  "**/.hg/**",
  "**/CVS/**",
  "/.lock-wscript",
  "/.wafpickle-*",
  "/build/config.gypi",
  "npm-debug.log",
  "**/.npmrc",
  ".*.swp",
  ".DS_Store",
  "**/.DS_Store/**",
  "._*",
  "**/._*/**",
  "*.orig",
  "/archived-packages/**",
];

class Walker {
  constructor({ dir, parent = null, pkg = null, extraIgnores = [], requiredFiles = [], exact }) {
    this.dir = dir;
    this.basename = path.basename(dir);
    this.parent = parent;
    this.root = parent ? parent.root : dir;
    this.result = parent ? parent.result : new Set();
    this.pkg = pkg;
    this.exact = exact;
    this.requiredFiles = requiredFiles;
    this.ignoreFiles = pkg
      ? [DEFAULT_RULES, "package.json", ".npmignore", ".gitignore", STRICT_RULES]
      : [DEFAULT_RULES, ".npmignore", ".gitignore", STRICT_RULES];
    this.rules = new Map();
    this.setRules(DEFAULT_RULES, [...DEFAULT_IGNORES, ...extraIgnores]);
    if (!pkg) {
      this.setRules(STRICT_RULES, ["/.git", ...requiredFiles.map((file) => `!${file}`)]);
    }
  }

  setRules(name, lines) {
    const rules = lines
      .join("\n")
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter((line) => line !== "" && !line.startsWith("#"))
      .map((line) => new Rule(line));
    this.rules.set(name, rules);
  }

  // Rules that come from package.json: the `files` list, and the files npm
  // publishes whatever the other rules say.
  setPackageRules() {
    const { files, main, browser } = this.pkg;
    const strict = [
      "/.git",
      "!/package.json",
      "!/readme{,.*[^~$]}",
      "!/copying{,.*[^~$]}",
      "!/license{,.*[^~$]}",
      "!/licence{,.*[^~$]}",
      "/.git",
      "/node_modules",
      ".npmrc",
      "/package-lock.json",
      "/yarn.lock",
      "/pnpm-lock.yaml",
      "/bun.lockb",
    ];
    if (Array.isArray(files)) {
      const included = [];
      for (let file of files.filter((entry) => typeof entry === "string")) {
        if (file.startsWith("./")) {
          file = file.slice(1);
        }
        if (file.endsWith("/*")) {
          file += "*";
        }
        const inverse = `!${file}`;
        let stat = null;
        try {
          stat = fs.lstatSync(path.join(this.dir, file.replace(/^!+/, "")));
        } catch {
          // Not an existing path, so a pattern.
          included.push(inverse);
          continue;
        }
        if (stat.isFile()) {
          strict.unshift(inverse);
          this.requiredFiles.push(file.startsWith("/") ? file.slice(1) : file);
        } else if (stat.isDirectory()) {
          included.push(inverse, `${inverse}/**`);
        }
      }
      this.setRules("package.json", ["*", ...included]);
    }
    if (browser) {
      strict.push(`!/${browser}`);
    }
    if (main) {
      strict.push(`!/${main}`);
    }
    for (const target of Object.values(packageCommands(this.pkg))) {
      strict.push(`!/${target}`);
    }
    this.setRules(STRICT_RULES, strict);
  }

  readIgnoreFiles(entries) {
    for (const name of entries) {
      if (name === "package.json" && this.pkg) {
        this.setPackageRules();
      } else if ((name === ".npmignore" || name === ".gitignore") && isFile(path.join(this.dir, name))) {
        this.setRules(name, [fs.readFileSync(path.join(this.dir, name), "utf8")]);
      }
    }
    // A `files` list replaces both ignore files, and .npmignore replaces .gitignore.
    if (this.rules.has("package.json")) {
      this.rules.delete(".npmignore");
      this.rules.delete(".gitignore");
    } else if (this.rules.has(".npmignore")) {
      this.rules.delete(".gitignore");
    }
  }

  walk() {
    const entries = fs.readdirSync(this.dir);
    this.readIgnoreFiles(entries);
    for (const entry of entries) {
      const asFile = this.includes(entry);
      const asDir = this.includes(entry, true);
      // npm refuses names that are invalid on Windows.
      if ((!asFile && !asDir) || entry.includes("*")) {
        continue;
      }
      const absolute = path.join(this.dir, entry);
      const stat = fs.lstatSync(absolute);
      if (stat.isFile() && asFile) {
        this.result.add(path.relative(this.root, absolute));
      } else if (stat.isDirectory() && asDir) {
        new Walker({
          dir: absolute,
          parent: this,
          exact: asFile || this.includes(`${entry}/`),
          requiredFiles: this.requiredFiles
            .filter((file) => path.posix.relative(file, entry) === "..")
            .map((file) => path.posix.relative(entry, file)),
        }).walk();
      }
      // Anything else, such as a symlink, is never published.
    }
    return this;
  }

  // Whether an entry of this directory is published. `partial` asks about
  // the entry as a directory that published files may be under.
  includes(entry, partial = false, entryBasename = undefined) {
    let included = true;
    if (this.parent) {
      included = this.parent.includes(`${this.basename}/${entry}`, partial, entryBasename || entry);
      if (!included && !this.exact) {
        return false;
      }
    }
    for (const name of this.ignoreFiles) {
      for (const rule of this.rules.get(name) ?? []) {
        // A rule can only flip the current state: an ignore rule applies to
        // an included entry, and a negated rule to an ignored one.
        if (rule.negate === included) {
          continue;
        }
        const relative =
          entryBasename && rule.globParts.some((parts) => parts.length <= (parts[parts.length - 1] ? 1 : 2));
        const matchesDir = (candidate) =>
          rule.match(`/${candidate}/`) ||
          rule.match(`${candidate}/`) ||
          (rule.negate && (rule.match(`/${candidate}`, true) || rule.match(candidate, true)));
        if (
          rule.match(`/${entry}`) ||
          rule.match(entry) ||
          (partial && (matchesDir(entry) || (relative && matchesDir(entryBasename))))
        ) {
          included = rule.negate;
        }
      }
    }
    return included;
  }
}

// The member directories of a workspace root, as absolute paths.
function workspaceDirs(root, pkg) {
  const patterns = Array.isArray(pkg.workspaces) ? pkg.workspaces : pkg.workspaces?.packages;
  if (!Array.isArray(patterns)) {
    return [];
  }
  // Unlike a rule of an ignore file, a pattern is matched as written: the
  // case counts, and `*` does not match a name that starts with a dot.
  const rules = patterns
    .filter((pattern) => typeof pattern === "string")
    .map((pattern) => pattern.replace(/^(!*)\.\//, "$1").replace(/\/+$/, ""))
    .map((pattern) => new Rule(pattern, { matchBase: false, dot: false, nocase: false }));
  const members = [];
  const visit = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (!entry.isDirectory() || entry.name === "node_modules" || entry.name === ".git") {
        continue;
      }
      const absolute = path.join(dir, entry.name);
      const relative = path.relative(root, absolute).split(path.sep).join("/");
      let member = false;
      for (const rule of rules) {
        if (rule.match(relative)) {
          member = !rule.negate;
        }
      }
      if (member && isFile(path.join(absolute, "package.json"))) {
        members.push(absolute);
      }
      visit(absolute);
    }
  };
  visit(root);
  return members;
}

// The ignore rules that npm adds for a member of a workspace: it also obeys
// the ignore files between the workspace root and itself.
//
// The root of a workspace gets none. `npm publish` run there publishes the
// members with it, unless `files` or an ignore file says otherwise.
function workspaceIgnores(dir, sourceRoot) {
  for (let root = path.dirname(dir); isInside(root, sourceRoot); root = path.dirname(root)) {
    const rootPkgFile = path.join(root, "package.json");
    const rootPkg = isFile(rootPkgFile) ? readJson(rootPkgFile) : null;
    if (rootPkg?.workspaces && workspaceDirs(root, rootPkg).includes(dir)) {
      const ignores = [];
      const between = path.relative(root, path.dirname(dir)).split(path.sep).filter(Boolean);
      for (let i = 0, current = root; i <= between.length; current = path.join(current, between[i++] ?? "")) {
        const file = [".npmignore", ".gitignore"].map((name) => path.join(current, name)).find(isFile);
        if (file) {
          ignores.push(fs.readFileSync(file, "utf8"));
        }
      }
      return ignores;
    }
    if (root === path.dirname(root)) {
      break;
    }
  }
  return [];
}

function isInside(dir, root) {
  const relative = path.relative(root, dir);
  return relative === "" || (!relative.startsWith("..") && !path.isAbsolute(relative));
}

// The files of the package in `dir` that npm would publish, relative to it.
function selectFiles(dir, pkg, sourceRoot) {
  const bundled = pkg.bundleDependencies ?? pkg.bundledDependencies;
  if (bundled === true || (Array.isArray(bundled) && bundled.length > 0)) {
    fail(
      "the package bundles dependencies (bundleDependencies), which a bin must not contain. " +
        "Build it with js-build-commands or override-build after removing them.",
    );
  }
  const walker = new Walker({ dir, pkg, extraIgnores: workspaceIgnores(dir, sourceRoot) });
  return [...walker.walk().result].map((file) => file.split(path.sep).join("/")).sort();
}

// ---------------------------------------------------------------------------
// Entry points

// The `exports` conditions that Node and TypeScript resolve, and `browser`
// for the libraries that also run there. A target under another condition,
// such as "development" or "source", often points at files that are not
// published, so those are not checked.
const CHECKED_CONDITIONS = new Set([
  "browser",
  "default",
  "import",
  "module-sync",
  "node",
  "node-addons",
  "require",
  "types",
]);

// A target of `exports` that has a `*`, as a regular expression. It is not a
// glob: the `*` stands for any text, slashes included.
function exportPattern(target) {
  const literal = (text) => text.replace(/[\\^$.*+?()[\]{}|]/g, "\\$&");
  return new RegExp(`^${target.split("*").map(literal).join(".*")}$`, "s");
}

function missingExports(exported, files) {
  if (typeof exported === "string") {
    if (!exported.startsWith("./")) {
      return [];
    }
    const target = exported.slice(2);
    let present = files.has(target);
    if (target.includes("*")) {
      const pattern = exportPattern(target);
      present = [...files].some((file) => pattern.test(file));
    } else if (target.endsWith("/")) {
      present = [...files].some((file) => file.startsWith(target));
    }
    return present ? [] : [exported];
  }
  if (Array.isArray(exported)) {
    // A list of alternatives: one usable alternative is enough.
    const missing = exported.map((alternative) => missingExports(alternative, files));
    return missing.some((list) => list.length === 0) ? [] : missing.flat();
  }
  if (isObject(exported)) {
    return Object.entries(exported)
      .filter(([key]) => key.startsWith(".") || CHECKED_CONDITIONS.has(key))
      .flatMap(([, value]) => missingExports(value, files));
  }
  return [];
}

// A build that did not run leaves a package without its code, and nothing
// else reports it. Fail when a declared entry point is not among the files.
function checkEntryPoints(pkg, selected, ignored) {
  const files = new Set(selected);
  const clean = (target) => path.posix.join("/", target).slice(1);
  // Each entry is the field that declares the entry point and its target.
  const missing = [];
  if (typeof pkg.main === "string") {
    const main = clean(pkg.main);
    const candidates = ["", ".js", ".json", ".node", "/index.js", "/index.json", "/index.node"];
    if (!candidates.some((suffix) => files.has(main + suffix))) {
      missing.push(["main", pkg.main]);
    }
  }
  for (const field of ["types", "typings"]) {
    if (typeof pkg[field] === "string" && !files.has(clean(pkg[field]))) {
      missing.push([field, pkg[field]]);
    }
  }
  missing.push(...missingExports(pkg.exports, files).map((target) => ["exports", target]));

  const unexpected = missing.filter(([, target]) => !ignored.has(target));
  // A command cannot be ignored: its wrapper would have nothing to run.
  for (const [command, target] of Object.entries(packageCommands(pkg))) {
    if (!files.has(target)) {
      unexpected.push([`bin ${command}`, target]);
    }
  }
  if (unexpected.length) {
    fail(
      "these entry points of package.json are not among the files to publish:\n" +
        unexpected.map(([field, target]) => `  ${field}: ${target}\n`).join("") +
        "The package probably needs a build step: set js-build-commands if its " +
        "`build` script is not enough. If upstream does not publish these files " +
        "either, list them in js-ignore-entry-points.",
    );
  }
  for (const target of ignored) {
    if (!missing.some(([, missingTarget]) => missingTarget === target)) {
      fail(`js-ignore-entry-points lists '${target}', which is not a missing entry point`);
    }
  }
  for (const [field, target] of missing) {
    info(`ignoring the missing entry point ${field}: ${target}`);
  }
}

// ---------------------------------------------------------------------------
// Commands
//
// The script that a `bin` entry of package.json names is not executable once
// installed under /usr/share, and its `#!` line usually needs an `env` that a
// root made of slices does not have. So each command is a wrapper: a small
// executable that the plugin writes, in one of two forms.
//
//   Node   a Node script that runs the target as the main module. It needs
//          nothing but Node, and is the form of every ordinary command.
//   shell  a shell script that hands over to the interpreter of the target.
//          It costs a shell, and is for what the Node form cannot do: pass
//          options to Node, or run a target that is not written for Node.

// How a script is run, read from its `#!` line: the name of the interpreter,
// the program the line names and the arguments it passes. A script without
// such a line is taken to be for Node, as the command of an npm package
// rarely is for anything else.
//
// The line is split on blanks, as `env -S` and npm's cmd-shim split it. A
// line that only `env` or a shell could interpret is refused rather than
// guessed at: `{ problem }` is returned, for the caller to report.
function readInterpreter(file) {
  const head = Buffer.alloc(512);
  const descriptor = fs.openSync(file, "r");
  const length = fs.readSync(descriptor, head, 0, head.length, 0);
  fs.closeSync(descriptor);

  const start = head.subarray(0, length);
  if (start[0] !== 0x23 || start[1] !== 0x21) {
    if (start.includes(0)) {
      return { problem: "it is not a script" };
    }
    return { name: "node", program: "node", args: [] };
  }
  const end = start.indexOf("\n");
  const line = start.toString("utf8", 2, end < 0 ? length : end).trim();
  const unsupported = { problem: `its first line is not supported: #!${line}` };
  if (end < 0 && length === head.length) {
    return unsupported;
  }

  let words = line.split(/\s+/);
  if (path.basename(words[0]) === "env") {
    words = words.slice(words[1] === "-S" ? 2 : 1);
    // Any other option of `env`, or a variable, would need `env` itself.
    if (words.length === 0 || words[0].startsWith("-") || words[0].includes("=")) {
      return unsupported;
    }
  }
  if (!words.every((word) => SHEBANG_WORD_RE.test(word))) {
    return unsupported;
  }
  const name = path.basename(words[0]);
  return { name: name === "nodejs" ? "node" : name, program: words[0], args: words.slice(1) };
}

// The Node form of a wrapper.
//
// Many CLIs only act when they are the program being run, which they detect
// with `require.main === module`, `import.meta.main` or the path in
// process.argv[1]. runMain() loads process.argv[1] as the main module, so all
// of these hold, for CommonJS and for ES modules. A wrapper runs on the
// versions of Node that this file runs on.
function nodeWrapper(node, target) {
  return `#!${node}\nprocess.argv[1] = ${JSON.stringify(target)};\nrequire("node:module").runMain();\n`;
}

// A string as one word of a shell command.
function shellQuote(text) {
  // Between double quotes, a shell only interprets these four characters.
  return `"${text.replace(/[\\"$`]/g, "\\$&")}"`;
}

// The shell form of a wrapper. It ends in `exec`, so that the interpreter
// replaces the shell: it receives the signals, and its exit status is the
// command's.
function shellWrapper(shell, command, target) {
  const words = command.map((word) => (SHEBANG_WORD_RE.test(word) ? word : shellQuote(word)));
  return `#!${shell}\nexec ${words.join(" ")} ${shellQuote(target)} "$@"\n`;
}

// The text of the wrapper that runs `target` with `interpreter`, given what
// readInterpreter() said of the target.
function wrapper(script, target, { interpreter, shell }) {
  if (script.name === "node" && script.args.length === 0) {
    return nodeWrapper(interpreter, target);
  }
  return shellWrapper(shell, [interpreter, ...script.args], target);
}

function writeExecutable(file, text) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.rmSync(file, { force: true });
  fs.writeFileSync(file, text, { mode: 0o755 });
  fs.chmodSync(file, 0o755);
}

// ---------------------------------------------------------------------------
// Steps

function loadContext(ignoredEntryPoints) {
  const cwd = process.cwd();
  const pkg = readJson(path.join(cwd, "package.json"));
  if (typeof pkg.name !== "string" || !NAME_RE.test(pkg.name)) {
    fail(`invalid package name: ${JSON.stringify(pkg.name)}`);
  }
  const sourceRoot = process.env.CRAFT_PART_BUILD || cwd;
  // The directories whose package.json takes part in the build: the package,
  // then the workspace roots above it.
  const packageDirs = [cwd];
  for (let dir = path.dirname(cwd); dir !== cwd && isInside(dir, sourceRoot); dir = path.dirname(dir)) {
    if (isFile(path.join(dir, "package.json"))) {
      packageDirs.push(dir);
    }
    if (dir === path.dirname(dir)) {
      break;
    }
  }
  return { cwd, pkg, sourceRoot, packageDirs, ignoredEntryPoints, stage: process.env.CRAFT_STAGE || null };
}

function findPackage(roots, name) {
  for (const root of roots) {
    const dir = path.join(root, name);
    if (isFile(path.join(dir, "package.json"))) {
      return fs.realpathSync(dir);
    }
  }
  return null;
}

// Link the dependencies named by the package.json of `dir`.
//
// Runtime dependencies come from the build root: the copies cut from
// build-slices or installed from Debian packages, and the ones staged by
// other parts of the same bin. devDependencies may also come from the tree
// that a js-npm-deps part staged. Whatever is found nowhere is left out.
function linkDependencies(context, dir) {
  const pkg = dir === context.cwd ? context.pkg : readJson(path.join(dir, "package.json"));
  // As in npm, an optional dependency overrides a regular one of the same
  // name, and a regular one overrides a peer. Keep in sync with
  // _get_dependencies() in js_plugin.py, so that the slices declare the links
  // that are made here.
  const optionalPeers = Object.entries(pkg.peerDependenciesMeta ?? {})
    .filter(([, meta]) => meta && meta.optional === true)
    .map(([name]) => [name, "*"]);
  const runtime = {
    ...Object.fromEntries(optionalPeers),
    ...pkg.peerDependencies,
    ...pkg.dependencies,
    ...pkg.optionalDependencies,
  };
  const all = { ...pkg.devDependencies, ...runtime };

  const buildRoots = [NODEJS_DIR];
  const helperRoots = [];
  if (context.stage) {
    buildRoots.unshift(path.join(context.stage, NODEJS_DIR));
    const helper = path.join(context.stage, NPM_DEPS_DIR);
    for (let relative = path.relative(context.sourceRoot, dir); ; relative = path.dirname(relative)) {
      helperRoots.push(path.join(helper, relative, "node_modules"));
      if (relative === "" || relative === ".") {
        break;
      }
    }
  }

  const modules = path.join(dir, "node_modules");
  const where = path.relative(context.cwd, dir) || ".";
  for (const name of Object.keys(all).sort()) {
    if (!NAME_RE.test(name)) {
      info(`skipping the dependency ${JSON.stringify(name)}: unsupported name`);
      continue;
    }
    const isRuntime = Object.hasOwn(runtime, name);
    const target = dependencyTarget(name, all[name]);
    const found = NAME_RE.test(target) && findPackage(isRuntime ? buildRoots : [...buildRoots, ...helperRoots], target);
    if (!found) {
      if (isRuntime) {
        info(
          `the dependency '${name}' is not in the build root (${NODEJS_DIR}/${target}). ` +
            `If the build needs it, add its slice to build-slices, probably ${guessSlice(target)}.`,
        );
      }
      continue;
    }
    const link = path.join(modules, name);
    const existing = fs.lstatSync(link, { throwIfNoEntry: false });
    if (existing && !existing.isSymbolicLink()) {
      // The source ships this directory itself.
      continue;
    }
    fs.mkdirSync(path.dirname(link), { recursive: true });
    if (existing) {
      // Not rmSync(): before Node 18.13, it refuses a symlink to a directory.
      fs.unlinkSync(link);
    }
    fs.symlinkSync(found, link);
    info(`linked ${path.join(where, "node_modules", name)} -> ${found}`);

    const commands = packageCommands(readJson(path.join(found, "package.json")));
    for (const [command, entry] of Object.entries(commands)) {
      const file = path.join(found, entry);
      if (!COMMAND_RE.test(command) || !isFile(file)) {
        continue;
      }
      // npm would link the script: the launcher is a wrapper instead, for the
      // reasons given with wrappers. It only serves the build, so it runs
      // under the Node of the build, or whatever else the `#!` line names.
      // One that cannot be written is no reason to stop: the build may not
      // need it.
      const script = readInterpreter(file);
      if (script.problem) {
        info(`no launcher for the command '${command}' of ${name}: ${script.problem}`);
        continue;
      }
      const interpreter = script.name === "node" ? process.execPath : script.program;
      writeExecutable(path.join(modules, ".bin", command), wrapper(script, file, { interpreter, shell: BUILD_SHELL }));
    }
  }
}

function stepLink(context) {
  for (const dir of context.packageDirs) {
    linkDependencies(context, dir);
  }
}

// Run the `build` script as `npm run build` would, without npm.
function stepBuild(context) {
  const scripts = isObject(context.pkg.scripts) ? context.pkg.scripts : {};
  if (typeof scripts.build !== "string") {
    info("package.json has no build script: nothing to build");
    return;
  }
  const binDirs = context.packageDirs.map((dir) => path.join(dir, "node_modules", ".bin"));
  for (const name of ["prebuild", "build", "postbuild"]) {
    if (typeof scripts[name] !== "string") {
      continue;
    }
    info(`running the ${name} script: ${scripts[name]}`);
    const result = spawnSync(BUILD_SHELL, ["-c", scripts[name]], {
      cwd: context.cwd,
      stdio: ["ignore", "inherit", "inherit"],
      env: {
        ...process.env,
        PATH: [...binDirs, process.env.PATH].join(path.delimiter),
        INIT_CWD: context.cwd,
        npm_lifecycle_event: name,
        npm_lifecycle_script: scripts[name],
        npm_node_execpath: process.execPath,
        npm_package_json: path.join(context.cwd, "package.json"),
        npm_package_name: context.pkg.name,
        npm_package_version: String(context.pkg.version ?? ""),
      },
    });
    if (result.error) {
      fail(`cannot run the ${name} script: ${result.error.message}`);
    }
    if (result.status !== 0) {
      fail(
        `the ${name} script failed (${result.signal ?? `exit code ${result.status}`}). ` +
          "The plugin runs it without npm: if it needs npm, or a tool that is not a " +
          "dependency, replace it with js-build-commands.",
      );
    }
  }
}

// The files that the `man` and `directories.man` fields declare as manual
// pages. A bin does not ship them.
function isManPage(pkg, file) {
  const clean = (target) => path.posix.join("/", target).slice(1);
  const pages = [pkg.man].flat().filter((page) => typeof page === "string");
  if (pages.some((page) => clean(page) === file)) {
    return true;
  }
  const dir = isObject(pkg.directories) && typeof pkg.directories.man === "string" ? clean(pkg.directories.man) : "";
  return dir !== "" && file.startsWith(`${dir}/`);
}

// The legal files that cover a package which has no licence file of its own.
//
// A member of a workspace is usually covered by the licence at the top of the
// repository. Upstream's publishing tools copy it into the tarball of each
// member, so it is not in the source of the member.
function inheritedLegalFiles(context, selected) {
  if (selected.some((file) => !file.includes("/") && LICENCE_RE.test(file))) {
    return [];
  }
  for (let dir = path.dirname(context.cwd); isInside(dir, context.sourceRoot); dir = path.dirname(dir)) {
    const isLegalFile = (entry) => LEGAL_RE.test(entry) && isFile(path.join(dir, entry));
    const entries = fs.readdirSync(dir);
    if (entries.some((entry) => LICENCE_RE.test(entry) && isLegalFile(entry))) {
      return entries.filter(isLegalFile).map((entry) => path.join(dir, entry));
    }
    if (dir === path.dirname(dir)) {
      break;
    }
  }
  info("no licence file found for the package");
  return [];
}

function installFile(source, destination) {
  fs.mkdirSync(path.dirname(destination), { recursive: true });
  // Written rather than copied: a copy made as root keeps the owner of the
  // source file. Nothing under /usr/share may be executable either, as
  // commands get a wrapper.
  fs.rmSync(destination, { force: true });
  fs.writeFileSync(destination, fs.readFileSync(source), { mode: 0o644 });
  fs.chmodSync(destination, 0o644);
}

function stepInstall(context) {
  const { cwd, pkg } = context;
  const install = process.env.CRAFT_PART_INSTALL;
  const bin = process.env.CRAFT_PROJECT_NAME;
  if (!install) {
    fail("CRAFT_PART_INSTALL is not set");
  }
  if (!bin || bin.includes("/")) {
    fail("CRAFT_PROJECT_NAME is not set");
  }

  const selected = selectFiles(cwd, pkg, context.sourceRoot);
  checkEntryPoints(pkg, selected, context.ignoredEntryPoints);

  const packageDir = path.join(install, NODEJS_DIR, pkg.name);
  const docDir = path.join(install, "usr/share/doc", bin);
  fs.rmSync(packageDir, { recursive: true, force: true });
  for (const file of selected) {
    if (isManPage(pkg, file)) {
      continue;
    }
    const topLevel = !file.includes("/");
    const isDocumentation = topLevel && (LEGAL_RE.test(file) || DOC_RE.test(file));
    installFile(path.join(cwd, file), path.join(isDocumentation ? docDir : packageDir, file));
  }
  for (const file of inheritedLegalFiles(context, selected)) {
    info(`using ${path.relative(cwd, file)} as a legal file of the package`);
    installFile(file, path.join(docDir, path.basename(file)));
  }

  for (const [command, target] of Object.entries(packageCommands(pkg))) {
    if (!COMMAND_RE.test(command)) {
      fail(`invalid command name in bin: ${JSON.stringify(command)}`);
    }
    const file = path.join(packageDir, target);
    if (!isFile(file)) {
      fail(`the bin target of '${command}' is not installed with the package: ${target}`);
    }
    const script = readInterpreter(file);
    if (script.problem) {
      fail(`cannot install the command '${command}' (${target}): ${script.problem}`);
    }
    // The slices of a command name what it needs to run, so only an
    // interpreter whose slice is known will do, at its path in Ubuntu.
    if (!Object.hasOwn(COMMAND_INTERPRETERS, script.name)) {
      fail(
        `cannot install the command '${command}' (${target}): it runs under '${script.name}', ` +
          `and the plugin only knows the slices of ${Object.keys(COMMAND_INTERPRETERS).join(", ")}`,
      );
    }
    writeExecutable(
      path.join(install, "usr/bin", command),
      wrapper(script, path.posix.join(NODEJS_DIR, pkg.name, target), {
        interpreter: COMMAND_INTERPRETERS[script.name],
        shell: COMMAND_SHELL,
      }),
    );
  }
  info(`installed ${pkg.name} to ${path.posix.join(NODEJS_DIR, pkg.name)}`);
}

function stepList(context) {
  for (const file of selectFiles(context.cwd, context.pkg, context.sourceRoot)) {
    console.log(file);
  }
}

const STEPS = { link: stepLink, build: stepBuild, install: stepInstall, list: stepList };

function main() {
  let parsed;
  try {
    parsed = parseArgs({
      args: process.argv.slice(2),
      allowPositionals: true,
      options: { "ignore-entry-point": { type: "string", multiple: true } },
    });
  } catch (error) {
    fail(error.message);
  }
  const steps = parsed.positionals;
  const unknown = steps.filter((step) => !Object.hasOwn(STEPS, step));
  if (steps.length === 0 || unknown.length) {
    fail(`expected steps among ${Object.keys(STEPS).join(", ")}, got: ${steps.join(" ")}`);
  }
  const context = loadContext(new Set(parsed.values["ignore-entry-point"]));
  for (const step of steps) {
    STEPS[step](context);
  }
}

main();
