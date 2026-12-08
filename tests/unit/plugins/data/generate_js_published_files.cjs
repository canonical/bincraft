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

// Generates js_published_files.json, the file-selection cases of the tests of
// the JS plugin.
//
// Each case is a package whose published files are asked from the real npm
// (`npm pack --dry-run --json`). test_js_build_script.py replays the result
// against the plugin's own implementation of npm's rules, so that a drift
// between the two shows.
//
// To add a case or to follow a new version of npm, with that npm on PATH:
//
//   node tests/unit/plugins/data/generate_js_published_files.cjs
//   make format-prettier
"use strict";

const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { execFileSync } = require("node:child_process");

// The files of every case, unless it sets `tree: false`.
const TREE = [
  "index.js", "cli.js", "README.md", "readme.txt", "LICENSE", "LICENSE-MIT.txt", "license.md~", "COPYING", "CHANGELOG.md", "NOTICE",
  "lib/a.js", "lib/b.js", "lib/a.test.js", "lib/sub/c.js", "lib/sub/c.d.ts", "lib/sub/deep/d.js", "lib/.hidden", "lib/x.orig",
  "src/a.ts", "src/sub/b.ts", "dist/index.js", "dist/index.d.ts", "dist/cjs/index.cjs", "dist/esm/index.mjs", "dist/a.map",
  "test/t.js", "test/fixtures/f.json", "docs/guide.md", "docs/api/ref.md", "bin/tool", "bin/other.js",
  ".eslintrc", ".npmrc", "sub/.npmrc", ".DS_Store", "._foo", "npm-debug.log", "sub/npm-debug.log", ".x.swp", "package-lock.json", "yarn.lock",
  "pnpm-lock.yaml", "node_modules/dep/index.js", "node_modules/dep/package.json", "sub/node_modules/x/index.js", "build/config.gypi", "build/out.js",
  "archived-packages/a.tgz", "types/index.d.ts", "man/tool.1", "examples/e1.js", "examples/nested/e2.js", "a b/c d.js", "Makefile",
  "sub/package.json", "sub/index.js", "sub/README.md", "sub/lib/z.js", "browser.js", "CVS/x", "sub/.git/y", ".github/workflows/ci.yml",
  "tsconfig.json", "data/a.json", "data/b.JSON", "data/c.txt", "Lib2/Up.js", "[brackets]/q.js", "weird{a,b}.js", "dot/.keep", "empty/.gitkeep",
];
// Symlinks of every case that uses TREE: npm never publishes one.
const SYMLINKS = { "link.js": "index.js", liblink: "lib" };

// A case is the fields of its package.json, plus:
//   _files  more files of the package, as a map of path to content
//   _dir    where the package is under the root of the source (default: the root)
//   _root   the files at the root of the source, for a member of a workspace
//   _tree   false to leave TREE out
const CASES = {
  nofiles: {},
  main_bin: { main: "lib/a.js", bin: { tool: "bin/tool", other: "./bin/other.js" }, browser: "browser.js" },
  files_dir: { files: ["lib", "dist/"] },
  files_glob: { files: ["lib/**/*.js", "dist/*", "types/*.d.ts"] },
  files_neg: { files: ["lib", "!lib/**/*.test.js", "!lib/sub/deep"] },
  files_neg2: { files: ["lib", "!lib/sub"] },
  files_dotslash: { files: ["./lib", "./index.js", "/dist/index.js", "docs/*"] },
  files_file: { files: ["index.js", "cli.js", "lib/sub/c.js", "bin/tool"] },
  files_star: { files: ["*.js", "*.md"] },
  files_brace: { files: ["{lib,dist}/**/*.{js,cjs}", "data/*.json"] },
  files_missing: { files: ["nope", "lib/nope/**", "index.js"] },
  files_all: { files: ["*"] },
  files_deep: { files: ["**/*.d.ts", "dist/**"] },
  files_lock: { files: ["package-lock.json", "node_modules", ".npmrc", "lib"] },
  files_empty: { files: [] },
  files_case: { files: ["LIB", "Data/*.json", "lib2"] },
  files_dirstar: { files: ["lib/*", "docs/**/*", "examples/"] },
  files_q: { files: ["lib/?.js", "data/[ab].json", "dist/**/index.*"] },
  files_ext: { files: ["lib/@(a|b).js", "dist/!(cjs)/**", "data/+(a|c).*"] },
  files_pkgjson_sub: { files: ["sub"] },
  files_hidden: { files: ["lib/.hidden", ".eslintrc", "dot", ".github"] },
  files_brack: { files: ["[brackets]", "a b", "weird{a,b}.js"] },
  files_negall: { files: ["lib", "!*.js"] },
  files_negdir: { files: ["dist", "!dist/cjs/", "!**/*.map"] },
  files_main: { files: ["lib"], main: "./dist/index.js", bin: "cli.js", types: "types/index.d.ts" },
  npmignore: { _files: { ".npmignore": "test\ndocs/\n*.map\n/src\nexamples/**\n!examples/e1.js\n# c\n\nlib/sub/deep\n*.ts\n!*.d.ts\n" } },
  npmignore_neg: { _files: { ".npmignore": "*\n!lib/**\n!index.js\n" } },
  npmignore_neg2: { _files: { ".npmignore": "/*\n!/lib\n!/dist\n/dist/cjs\n" } },
  npmignore_readme: { main: "index.js", _files: { ".npmignore": "README.md\nLICENSE\npackage.json\nindex.js\nCHANGELOG.md\n" } },
  gitignore: { _files: { ".gitignore": "dist\nnode_modules\n*.log\n/build\n" } },
  both: { _files: { ".gitignore": "dist\nlib\n", ".npmignore": "src\ntest\n" } },
  both_files: { files: ["lib", "dist", "src"], _files: { ".gitignore": "dist\nlib\n", ".npmignore": "src\n" } },
  nested_ignore: { _files: { ".npmignore": "test\n", "lib/.npmignore": "sub\n*.test.js\n", "dist/.gitignore": "cjs\n", "docs/.gitignore": "*\n!api\n!api/**\n" } },
  nested_ignore_files: { files: ["lib", "dist", "docs"], _files: { "lib/.npmignore": "sub\n*.test.js\n", "dist/.gitignore": "cjs\n", "lib/sub/.gitignore": "deep\n" } },
  nested_git_npm: { _files: { "lib/.npmignore": "b.js\n", "lib/.gitignore": "a.js\n", "lib/sub/.gitignore": "*.ts\n" } },
  ignore_slashes: { _files: { ".npmignore": "lib/sub/\n/docs/api\ndata/*.json\n**/fixtures\ntest/**/*.js\n" } },
  ignore_dblstar: { _files: { ".npmignore": "**/sub/**\n**/*.md\n" } },
  ignore_trailing: { _files: { ".npmignore": "lib/**\n!lib/sub/**\n" } },
  ignore_spaces: { _files: { ".npmignore": "  test  \n\t docs\n a b\r\n*.map\r\n" } },
  ignore_case: { _files: { ".npmignore": "LIB/A.JS\nreadme.TXT\nDATA\n" } },
  ignore_negdir: { _files: { ".npmignore": "lib\n!lib/sub/c.js\n" } },
  ignore_bang: { _files: { ".npmignore": "!!test\n!!!docs\ndocs\n" } },
  files_and_nested_neg: { files: ["lib", "!lib/sub/*.ts", "dist/**/*.js"], _files: { "dist/.npmignore": "!a.map\nesm\n" } },
  // A member of a workspace also obeys the ignore file at the root.
  workspace_member: {
    _tree: false,
    _dir: "packages/member",
    _root: {
      "package.json": JSON.stringify({ name: "root", version: "1.0.0", private: true, workspaces: ["packages/*"] }),
      ".gitignore": "dist\n*.log\n",
      "LICENSE": "x\n",
    },
    _files: { "index.js": "x\n", "dist/out.js": "x\n", "debug.log": "x\n", "lib/a.js": "x\n", "README.md": "x\n" },
  },
  workspace_member_files: {
    _tree: false,
    _dir: "packages/member",
    files: ["dist"],
    _root: {
      "package.json": JSON.stringify({ name: "root", version: "1.0.0", private: true, workspaces: ["packages/*"] }),
      ".gitignore": "dist\n",
    },
    _files: { "index.js": "x\n", "dist/out.js": "x\n", "lib/a.js": "x\n" },
  },
  // A pattern of `workspaces` is matched as written: these two directories are
  // not members, so they do not obey the ignore file at the root.
  workspace_other_case: {
    _tree: false,
    _dir: "packages/member",
    _root: {
      "package.json": JSON.stringify({ name: "root", version: "1.0.0", private: true, workspaces: ["Packages/*"] }),
      ".gitignore": "dist\n",
    },
    _files: { "index.js": "x\n", "dist/out.js": "x\n" },
  },
  workspace_hidden_directory: {
    _tree: false,
    _dir: "packages/.member",
    _root: {
      "package.json": JSON.stringify({ name: "root", version: "1.0.0", private: true, workspaces: ["packages/*"] }),
      ".gitignore": "dist\n",
    },
    _files: { "index.js": "x\n", "dist/out.js": "x\n" },
  },
  // The root of a workspace publishes its members with it.
  workspace_root: {
    _tree: false,
    workspaces: ["packages/*", "tools/one"],
    _files: {
      "index.js": "x\n",
      "packages/a/package.json": JSON.stringify({ name: "a", version: "1.0.0" }),
      "packages/a/index.js": "x\n",
      "packages/notes.txt": "x\n",
      "tools/one/package.json": JSON.stringify({ name: "one", version: "1.0.0" }),
      "tools/one/index.js": "x\n",
      "tools/two/index.js": "x\n",
    },
  },
};

const TREE_FILES = Object.fromEntries(
  TREE.map((file) => [file, file.endsWith("package.json") ? '{"name":"inner","version":"1.0.0"}' : "x\n"]),
);

function write(file, content) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, content);
}

const output = path.join(__dirname, "js_published_files.json");
const work = fs.mkdtempSync(path.join(os.tmpdir(), "js-packlist-"));
const cases = {};
for (const [name, spec] of Object.entries(CASES)) {
  const { _files = {}, _dir = ".", _root = {}, _tree = true, ...fields } = spec;
  const root = path.join(work, name);
  const dir = path.join(root, _dir);
  const pkg = { name: `case-${name.replace(/_/g, "-")}`, version: "1.0.0", ...fields };
  const files = { ...(_tree ? TREE_FILES : {}), ..._files };
  for (const [file, content] of Object.entries(_root)) {
    write(path.join(root, file), content);
  }
  for (const [file, content] of Object.entries(files)) {
    write(path.join(dir, file), content);
  }
  write(path.join(dir, "package.json"), JSON.stringify(pkg, null, 2));
  const symlinks = _tree ? SYMLINKS : {};
  for (const [link, target] of Object.entries(symlinks)) {
    fs.symlinkSync(target, path.join(dir, link));
  }
  const packed = JSON.parse(execFileSync("npm", ["pack", "--dry-run", "--json"], { cwd: dir, stdio: ["ignore", "pipe", "ignore"] }));
  cases[name] = {
    package: pkg,
    dir: _dir,
    root: _root,
    tree: _tree,
    files: _files,
    expected: packed[0].files.map((file) => file.path).sort(),
  };
}
fs.rmSync(work, { recursive: true });
const npm = execFileSync("npm", ["--version"], { encoding: "utf8" }).trim();
const data = {
  comment: [
    "The files that npm publishes for a set of packages, as `npm pack --dry-run --json` reports them.",
    "Generated with generate_js_published_files.cjs, next to this file. Do not edit by hand.",
  ],
  npm,
  tree: { files: TREE_FILES, symlinks: SYMLINKS },
  cases,
};
fs.writeFileSync(output, `${JSON.stringify(data, null, 1)}\n`);
console.log(`${Object.keys(cases).length} cases, npm ${npm}`);
