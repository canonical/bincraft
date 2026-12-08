# JS slicing proof of concept

This directory builds seven real npm packages as bins with the `js` plugin of
[#145](https://github.com/canonical/bincraft/pull/145), and checks the result
with Chisel and Node. Each bin takes its runtime dependencies from the bins
built before it, through `build-slices`.

For these seven packages, an npm package can be built without npm, sliced, and
run from a root that Chisel cut. Five of them need build commands written by
hand, which is the main finding.

Status on 2026-12-03: every check below passes.

## Results

### The seven bins

| Bin                             | Version | Build                     | Runtime dependencies in `build-slices`      |
| :------------------------------ | :------ | :------------------------ | :------------------------------------------ |
| `js-commander`                  | 10.0.1  | Default (no build script) | None                                        |
| `js-csv-parse`                  | 5.6.0   | `js-build-commands`       | None                                        |
| `js-csv-stringify`              | 6.8.3   | `js-build-commands`       | None                                        |
| `js-racing-data-converter`      | 1.4.0   | Default (`tsc`)           | `commander`, `csv-parse`, `csv-stringify`   |
| `js-jridgewell-sourcemap-codec` | 1.6.0   | `js-build-commands`       | None                                        |
| `js-modern-tar`                 | 0.8.7   | `js-build-commands`       | None                                        |
| `js-maplint`                    | 0.8.2   | `js-build-commands`       | `@jridgewell/sourcemap-codec`, `modern-tar` |

Every runtime dependency came through `build-slices`, from the mocked store.
Six of the seven bins take their build tools, such as the TypeScript compiler,
from the npm registry, with a `js-npm-deps` part.

### What Bincraft generates

This is the package slices file of `js-racing-data-converter`, as generated,
without its header comment:

<!-- prettier-ignore -->
```yaml
package: js-racing-data-converter
essential:
  bin-js-racing-data-converter_copyright:
slices:
  libs:
    essential:
      bin-js-commander_libs:
      bin-js-csv-parse_libs:
      bin-js-csv-stringify_libs:
    contents:
      /usr/share/nodejs/racing-data-converter/lib/**:
      /usr/share/nodejs/racing-data-converter/node_modules/commander: {symlink: ../../commander}
      /usr/share/nodejs/racing-data-converter/node_modules/csv-parse: {symlink: ../../csv-parse}
      /usr/share/nodejs/racing-data-converter/node_modules/csv-stringify: {symlink: ../../csv-stringify}
      /usr/share/nodejs/racing-data-converter/package.json:
  scripts:
    essential:
      bin-js-racing-data-converter_libs:
      nodejs_bins: {arch: [amd64, arm64, armhf, ppc64el, riscv64, s390x]}
    contents:
      /usr/bin/racing-data-converter:
  copyright:
    contents:
      /usr/share/doc/js-racing-data-converter/LICENSE:
```

The plugin reads the three dependencies from `package.json`. Each one gets an
essential, whose name is guessed from the npm name, and a symlink, because
`import` only looks in `node_modules`. The file of each bin is next to its
recipe, as `recipes/<bin>/<bin>-generated-expected.yaml`.

### Checks

`run.sh check` does these, and fails if one does not hold:

- **The generated files are the recorded ones.** Each is compared with the
  `<bin>-generated-expected.yaml` of its recipe.
- **Every generated file loads in Chisel.** The 16 slices of the 7 bins load
  with `chisel info` from the mocked release.
- **A cut root holds what the command needs.** Cutting
  `bin-js-racing-data-converter_scripts` brings the three dependencies. The
  three symlinks resolve, and the root has no shell.
- **The command works in that root.** `racing-data-converter` prints its version
  and its help, and converts a CSV file.
- **An ES module imports through a symlink.** `import "csv-parse"` resolves to
  `/usr/share/nodejs/csv-parse/lib/index.js`. `maplint`, an ES module with a
  scoped dependency, lints a source map in a root of its own.

Two more checks are in the `plugin-js` spread task of #145:

- **A guarded command runs as the main module.** A CommonJS command guarded by
  `require.main === module` and an ES module command guarded by
  `process.argv[1]` both run, and their arguments pass through.
- **A command that needs a shell gets one.** A command whose first line passes
  an option to Node, and a shell script, both run in a root cut with the shell
  slices that the plugin listed.

### Compared with what upstream published

`run.sh check` also compares each bin with the tarball that upstream published
to the npm registry for the same version:

| Bin                             | Files | Identical | Differences                                                     |
| :------------------------------ | ----: | --------: | :-------------------------------------------------------------- |
| `js-commander`                  |    13 |        13 | None.                                                           |
| `js-jridgewell-sourcemap-codec` |    32 |        32 | None.                                                           |
| `js-csv-parse`                  |    30 |        29 | `package.json`: npm adds `gitHead` when it publishes.           |
| `js-csv-stringify`              |    26 |        25 | `package.json`: `gitHead`.                                      |
| `js-racing-data-converter`      |   231 |       229 | Line endings of two files, and 10 files that only upstream has. |
| `js-modern-tar`                 |     9 |         8 | `package.json`: the version is 0.8.6 at the tag v0.8.7.         |
| `js-maplint`                    |     8 |         7 | `package.json`: the version is `0.0.0-dev` at the tag 0.8.2.    |

For `js-racing-data-converter`, `LICENSE` and `README.md` have CRLF line endings
in the tarball. The 10 files that only upstream has are 9 stale build outputs,
which the source of v1.4.0 cannot produce, and a manual page.

The file selection never differed from npm's. Every difference comes from what
upstream did around publishing. Each one is explained in the
`upstream-*` files of the recipe, and the check fails on any other.

## Run it

```bash
experiments/js-poc/container.sh setup       # an LXD container of Ubuntu 26.04 with Bincraft and its Chisel
experiments/js-poc/container.sh poc all     # build, publish and check the seven bins (about 15 minutes)
experiments/js-poc/container.sh spread-js   # the commands of the plugin-js spread task
experiments/js-poc/container.sh unit        # the unit tests
```

The host needs `lxc`, `uv`, `go` and `git`. A container is needed because a part
with `build-slices` is built as root in a chroot, with `--destructive-mode`.
The build needs the network: it clones the sources from GitHub, installs the
`node` snap, and takes build tools from the npm registry.

| File                                          | Purpose                                                                    |
| :-------------------------------------------- | :------------------------------------------------------------------------- |
| `container.sh`                                | Runs everything in a container, with Bincraft taken from the working tree. |
| `run.sh`                                      | Builds each bin, publishes it to the mock, then checks.                    |
| `recipes/<bin>/bincraft.yaml`                 | The seven recipes.                                                         |
| `recipes/<bin>/<bin>-generated-expected.yaml` | The package slices file that Bincraft generates for the bin.               |
| `recipes/<bin>/upstream-*`                    | The explained differences from upstream's tarball.                         |

A bin can only be named in `build-slices` once it is published, and nothing
publishes these. `run.sh` uses `tests/spread/chisel-mock/chisel-mock.py`
instead: a local copy of the release and of the bin store, where it publishes
each bin as soon as it is built.

## Findings

1. **The default build worked unchanged for one of the six packages that have a
   build script.** The other five need `js-build-commands`:

    | Package                       | Reason                                                                   |
    | :---------------------------- | :----------------------------------------------------------------------- |
    | `csv-parse`, `csv-stringify`  | The `build` script calls `npm run` and `npx`.                            |
    | `@jridgewell/sourcemap-codec` | The `build` script calls `run-s`, which runs npm.                        |
    | `modern-tar`                  | `tsdown` reads a `.ts` config file, which Ubuntu's Node 22 cannot load.  |
    | `maplint`                     | The same, and `tsdown` runs `publint` and `attw`, which call `npm pack`. |

    If this holds beyond seven packages, most recipes will carry
    `js-build-commands`, and whatever writes those commands matters more than
    the default build.

2. **The build root needs three slices.** `base-files_bin`, `bash_bins` and
   `nodejs_bins` are enough for a package with no other tool in its build.
   Without `base-files_bin`, Craft Parts cannot find the build script it wrote.

3. **An entry point may be missing upstream too.** `csv-parse` 5.6.0 declares
   `./dist/cjs/stream.cjs` in `exports`, and upstream's own tarball lacks it.
   The plugin checks that the entry points are among the files, and would
   reject the package. The key `js-ignore-entry-points` lists targets that may
   be missing. A missing `bin` target cannot be ignored.

4. **A missing runtime dependency is reported and skipped.** The build log
   names the slice to add:
   `add its slice to build-slices, probably bin-js-commander_libs`. A package
   with no build step still builds without its dependencies.

5. **The plugin writes its own launchers for build tools.** The commands in
   `node_modules/.bin` usually start with `#!/usr/bin/env node`, and a sliced
   root has no `env`. The plugin writes launchers that call Node directly, so
   the build root does not need `coreutils_env`.

6. **A workspace member has no licence file.** Upstream's publishing tools copy
   the root `LICENSE` into each member's tarball. The plugin takes the legal
   files of the nearest parent directory, and says so in the build log.

7. **`bundleDependencies` fails the build.** A bin must not contain a copy of
   another package. This default has not been agreed with anyone.

8. **A bundler copies the code of a development dependency into the bin.**
   `maplint`'s output contains `valibot`, which the `js-npm-deps` part took
   from the npm registry. Upstream's tarball contains the same code.

9. **The version in `package.json` can be wrong at the tag.** `maplint` and
   `modern-tar` set it when they publish. The bin ships the file from the
   repository, so the `package.json` of `js-maplint` 0.8.2 says `0.0.0-dev`,
   and that of `js-modern-tar` 0.8.7 says `0.8.6`. Nothing was done about it.

10. **`bincraft pack` works with a bin in `build-slices`,** in destructive mode
    against the mock.

11. **A shell wrapper is needed for two kinds of command, and only those.**
    Every command of the seven bins gets a wrapper that is a Node script, which
    needs no shell in the root. The plugin writes a shell script instead when
    the first line of the target passes options to Node, as in
    `#!/usr/bin/env -S node --no-warnings`, or names `sh` or `bash`. Three
    limits came out of it:
    - A Bash script needs `bash_bins` as well as the slices of `sh`. Without
      it, the command exits 127 in the cut root.
    - A target for any other interpreter, such as Python or Perl, fails the
      build. The plugin could not name the slice that provides the interpreter,
      and the command would only fail once cut.
    - A first line that sets a variable, or passes `env` an option other than
      `-S`, fails the build too. Running it would take `env` itself.

    If a shell wrapper is preferred for every command, the switch is one
    condition in `wrapper()` of `bincraft/plugins/js/build.cjs`. The slices
    follow, because the plugin reads the essentials from the wrapper it wrote.

## Not done

- **Packages with compiled code, web applications, and `@types/*` packages.**
  The seven packages are libraries, command-line tools and members of a
  workspace. The `types` slice of an `@types/*` package is only covered by unit
  tests.
- **A runtime dependency from the npm registry.** The plugin never links one
  from the `js-npm-deps` tree. No bin here needed it.
- **A build against the mock in managed mode.** `run.sh` builds in destructive
  mode. The spread task of #145 builds in managed mode, but with no bin in
  `build-slices`: it uses the mock only on the host, to cut.
- **Names that differ from the guess.** The plugin names the bin of a
  dependency after its npm name: `commander` gives `js-commander`, and
  `@jridgewell/sourcemap-codec` gives `js-jridgewell-sourcemap-codec`. A bin
  that is named differently makes the essential wrong.
