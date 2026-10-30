// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestCtlSetupGo_Help(t *testing.T) {
	inv := invoke(t, ctlName, setupSubcommandName, goSetupSubcommandName, "-h")
	check(t,
		inv.ExpectExitCode(64),
		inv.ExpectStdout(""),
		inv.ExpectStderr(`<IGNORE>
Usage: pkgproxyctl setup go [OPTIONS]

Print how to make the go command fetch modules through pkgproxy.

On a terminal it explains each step. Otherwise it prints only the
commands, ready to be piped to sh.

Available options:
  -addr string
    <TAB>pkgproxy's -addr; taken from the running pkgproxy when not given (default ":3142")
  -base-path string
    <TAB>pkgproxy's -go-base-path (default "/go")
  -undo
    <TAB>print commands to undo this setup instead of applying it
`))
}

func TestCtlSetupGo(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, goSetupSubcommandName, "-addr", testAddr, "-base-path", "/gomod")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("{\ngo env -w GOPROXY=http://192.0.2.1:3142/gomod,direct\n}\n"),
		inv.ExpectStderr(""))
}

func TestCtlSetupGo_Undo(t *testing.T) {
	noDaemon(t)

	inv := invoke(t, ctlName, setupSubcommandName, goSetupSubcommandName, "-undo")
	check(t,
		inv.ExpectExitCode(0),
		inv.ExpectStdout("{\nif goenv=$(go env GOENV) && [ -f \"$goenv\" ]; then go env -u GOPROXY; fi\n}\n"),
		inv.ExpectStderr(""))
}

// fakeGoScript is a go whose env file is $dir/env: "go env GOENV" names
// it, and "go env -u" and "go env -w" fail as the real ones do when it is
// missing, or write it. Every call is logged to $dir/go.log.
const fakeGoScript = `#!/bin/sh
d=%s
printf '%%s\n' "$*" >>"$d/go.log"
case "$1 $2" in
"env GOENV") echo "$d/env" ;;
"env -u")
  [ -f "$d/env" ] || { echo "go: reading go env config: open $d/env: no such file or directory" >&2; exit 1; }
  grep -v "^$3=" "$d/env" >"$d/env.new"; mv "$d/env.new" "$d/env" ;;
"env -w") printf '%%s\n' "$3" >>"$d/env" ;;
*) exit 2 ;;
esac
`

// TestCtlSetupGo_UndoRuns runs the piped scripts of setup go under the
// test shells with a fake go: undo before setting up, for a user who never
// ran go env -w, used to fail with "reading go env config: no such file
// or directory". Undo before setup, and undo twice, must succeed and
// change nothing; undo after setup removes GOPROXY.
func TestCtlSetupGo_UndoRuns(t *testing.T) {
	noDaemon(t)

	script := func(argv ...string) string {
		t.Helper()

		inv := invoke(t, append([]string{ctlName, setupSubcommandName, goSetupSubcommandName, "-addr", testAddr}, argv...)...)
		check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

		return inv.Stdout.String()
	}

	apply, undo := script(), script("-undo")

	for _, shell := range testShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "go"), []byte(fmt.Sprintf(fakeGoScript, shellQuote(dir))), 0o755); err != nil {
				t.Fatal(err)
			}

			run := func(what, script string) {
				t.Helper()

				if out, err := runScriptIn(shell, script, dir); err != nil || len(out) != 0 {
					t.Fatalf("%s failed (%v) or printed:\n%s", what, err, out)
				}
			}

			envFile := filepath.Join(dir, "env")

			run("undo before setup", undo)

			if _, err := os.Stat(envFile); err == nil {
				t.Fatal("undo before setup wrote the go env file")
			}

			run("setup", apply)
			run("undo", undo)
			run("undo again", undo)

			if data, err := os.ReadFile(envFile); err != nil || len(data) != 0 {
				t.Errorf("go env file after undo = %q (%v), want it empty", data, err)
			}
		})
	}
}
