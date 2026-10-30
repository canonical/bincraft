// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"gitlab.com/zygoon/go-cmdr"
	"gitlab.com/zygoon/go-cmdr/flagcmd"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// dockerDetectScript returns the first part of every printed docker
// setup/undo script: it refuses to run unless root (the daemon's
// configuration is a root-owned file and the daemon has to be restarted),
// then picks the daemon configuration file and restart command of the
// Docker snap if it is installed, and of the packaged docker daemon
// otherwise.
func dockerDetectScript(ctx context.Context) string {
	return `[ "$(id -u)" = 0 ] || ` + shellFail(dockerScriptMsgPrefix+l10n.D.Tr(ctx, "run this as root, e.g. by piping it to sudo sh")) + `
if [ -d /var/snap/docker/current/config ]; then DAEMON_JSON=/var/snap/docker/current/config/daemon.json; RESTART="snap restart docker"; else DAEMON_JSON=/etc/docker/daemon.json; RESTART="systemctl restart docker"; fi`
}

// dockerEditFailScript returns the command printed where the edit of an
// existing daemon.json did not come out as intended: it drops the half-made
// copy, leaves the original alone and says so. The message names the file
// through $DAEMON_JSON, expanded by the shell, so the %s in the translated
// text is spliced between two quoted halves rather than quoted itself.
func dockerEditFailScript(ctx context.Context) string {
	const mark = "\x00"

	msg := dockerScriptMsgPrefix + fmt.Sprintf(l10n.D.Tr(ctx, "cannot edit the existing %s; edit it by hand instead (see the same command run on a terminal)"), mark)
	before, after, _ := strings.Cut(msg, mark)

	return `rm -f "$DAEMON_JSON.pkgproxy"; echo ` + shellQuote(before) + `"$DAEMON_JSON"` + shellQuote(after) + ` >&2; exit 1`
}

// sedEscape escapes s for use as a literal in an extended regular expression
// or the replacement of an s### command of sed, with # as the delimiter.
func sedEscape(s string) string {
	var sb strings.Builder

	for _, r := range s {
		if strings.ContainsRune(`\.[]*^$(){}+?|/#&`, r) {
			sb.WriteByte('\\')
		}

		sb.WriteRune(r)
	}

	return sb.String()
}

// dockerDropMirrorSed returns the sed command (GNU or busybox, -z so a
// multi-line array is one record) that removes mirror from every JSON array
// in the text it is given, whichever position it has. It is what lets the
// scripts edit daemon.json with no jq: that is not installed on Ubuntu Core,
// where the only one to be had is a snap that can not write the file.
func dockerDropMirrorSed(mirror string) string {
	m := sedEscape(`"` + mirror + `"`)

	return `sed -z -E -e 's#` + m + `[[:space:]]*,[[:space:]]*##g' -e 's#,[[:space:]]*` + m + `##g' -e 's#` + m + `##g'`
}

// dockerDropEmptyMirrorsSed returns the sed command that removes a
// "registry-mirrors" key whose array is empty, with the comma that
// separates it from the next or the previous key: undoing the setup that
// added the only mirror leaves the file as it was without one, not with an
// empty list, which means the same to dockerd. A file left with no key at
// all is the empty object "{}".
func dockerDropEmptyMirrorsSed() string {
	empty := `"registry-mirrors"[[:space:]]*:[[:space:]]*\[[[:space:]]*\]`

	return `sed -z -E` +
		` -e 's#` + empty + `[[:space:]]*,[[:space:]]*##'` +
		` -e 's#,[[:space:]]*` + empty + `##'` +
		` -e 's#\{[[:space:]]*` + empty + `[[:space:]]*\}#{}#'`
}

// dockerPutMirrorSed returns the sed command that puts mirror first in the
// "registry-mirrors" array of the JSON object it is given, adding the key if
// there is none. It handles the layouts daemon.json realistically has; the
// caller checks the result.
func dockerPutMirrorSed(mirror string) string {
	m := sedEscape(`"` + mirror + `"`)
	key := `("registry-mirrors"[[:space:]]*:[[:space:]]*\[)`

	return `sed -z -E` +
		` -e 's#^[[:space:]]*\{[[:space:]]*\}[[:space:]]*$#{\n  "registry-mirrors": [` + m + `]\n}\n#' -e t` +
		` -e 's#` + key + `[[:space:]]*\]#\1` + m + `]#' -e t` +
		` -e 's#` + key + `([[:space:]]*[^][:space:]])#\1` + m + `,\2#' -e t` +
		` -e 's#\{#{\n  "registry-mirrors": [` + m + `],#'`
}

// dockerReplaceScript moves the edited copy over the daemon configuration
// file.
const dockerReplaceScript = `mv "$DAEMON_JSON.pkgproxy" "$DAEMON_JSON" || exit 1`

// dockerScriptMsgPrefix starts every message the docker scripts print.
const dockerScriptMsgPrefix = "pkgproxyctl setup docker: "

// dockerRestartScript restarts the daemon with the command dockerDetectScript
// picked.
const dockerRestartScript = `$RESTART`

// ctlSetupDockerCmd implements "pkgproxyctl setup docker": print
// copy-paste-ready instructions for adding pkgproxy to the Docker daemon's
// "registry-mirrors", so pulls from Docker Hub are cached.
type ctlSetupDockerCmd struct {
	addr string
	undo bool
}

func (cmd *ctlSetupDockerCmd) OneLinerContext(ctx context.Context) string {
	return l10n.D.Tr(ctx, "print how to make Docker pull Docker Hub images through pkgproxy")
}

func (cmd *ctlSetupDockerCmd) FlagSet(ctx context.Context) *flag.FlagSet {
	fl := flag.NewFlagSet(cmdr.Name(ctx), flag.ContinueOnError)
	addAddrFlag(ctx, fl, &cmd.addr)
	addUndoFlag(ctx, fl, &cmd.undo)

	return fl
}

func (cmd *ctlSetupDockerCmd) FlagUsageContext(ctx context.Context, fl *flag.FlagSet) {
	printSetupUsage(ctx, fl, l10n.D.Tr(ctx, "Print how to make the Docker daemon pull Docker Hub images through pkgproxy."))
}

func (cmd *ctlSetupDockerCmd) RunFlag(ctx context.Context, fl *flag.FlagSet) error {
	if err := rejectArgs(ctx, fl); err != nil {
		return err
	}

	applyDaemonInfo(ctx, fl, &cmd.addr, nil)

	_, stdout, _ := cmdr.Stdio(ctx)
	printDockerInstructions(ctx, stdout, cmd.addr, cmd.undo)

	return nil
}

func (cmd *ctlSetupDockerCmd) Run(ctx context.Context, args []string) error {
	return flagcmd.MakeCmd(cmd).Run(ctx, args)
}

// dockerMirrorURL returns the registry mirror URL the Docker daemon
// should be given, given the -addr pkgproxy listens on. Docker rejects a
// mirror URL with a path, which is why pkgproxy serves the registry side
// at the root.
func dockerMirrorURL(addr string) string {
	return proxyBaseURL(addr)
}

// dockerApplyScript returns the shell script (valid POSIX sh, safe to
// pipe to `sh`) that puts mirror first in the daemon's registry-mirrors
// (Docker tries them in order) and restarts the daemon, creating the
// configuration file if there is none.
func dockerApplyScript(ctx context.Context, mirror string) []string {
	return []string{
		dockerDetectScript(ctx),
		`mkdir -p "$(dirname "$DAEMON_JSON")"`,
		`if [ ! -s "$DAEMON_JSON" ]; then printf '{\n  "registry-mirrors": [%s]\n}\n' ` + shellQuote(`"`+mirror+`"`) + ` > "$DAEMON_JSON" || exit 1; else`,
		dockerDropMirrorSed(mirror) + ` "$DAEMON_JSON" | ` + dockerPutMirrorSed(mirror) + ` > "$DAEMON_JSON.pkgproxy" || { ` + dockerEditFailScript(ctx) + `; }`,
		`[ "$(tr -d ' \t\n' < "$DAEMON_JSON.pkgproxy" | grep -o '"registry-mirrors"' | wc -l)" = 1 ] && tr -d ' \t\n' < "$DAEMON_JSON.pkgproxy" | grep -qF ` + shellQuote(`"registry-mirrors":["`+mirror+`"`) + ` || { ` + dockerEditFailScript(ctx) + `; }`,
		dockerReplaceScript,
		`fi`,
		dockerRestartScript,
	}
}

// dockerUndoScript returns the shell script that removes mirror from the
// daemon's registry-mirrors, and the key when no mirror is left, and
// restarts the daemon. It leaves every other setting in the configuration
// file alone, and does nothing if there is no configuration file.
func dockerUndoScript(ctx context.Context, mirror string) []string {
	return []string{
		dockerDetectScript(ctx),
		`[ -s "$DAEMON_JSON" ] || exit 0`,
		dockerDropMirrorSed(mirror) + ` "$DAEMON_JSON" | ` + dockerDropEmptyMirrorsSed() + ` > "$DAEMON_JSON.pkgproxy" || { ` + dockerEditFailScript(ctx) + `; }`,
		`! grep -qF ` + shellQuote(`"`+mirror+`"`) + ` "$DAEMON_JSON.pkgproxy" || { ` + dockerEditFailScript(ctx) + `; }`,
		dockerReplaceScript,
		dockerRestartScript,
	}
}

// dockerScript returns dockerApplyScript, or dockerUndoScript when undo
// is true.
func dockerScript(ctx context.Context, mirror string, undo bool) []string {
	if undo {
		return dockerUndoScript(ctx, mirror)
	}

	return dockerApplyScript(ctx, mirror)
}

// printDockerInstructions writes copy-paste-ready Docker daemon
// configuration to w, or (when undo is true) what removes it. When
// isTerminalWriter returns false (stdout is not a TTY), only the
// executable script is printed so the output can be piped to `sh`.
func printDockerInstructions(ctx context.Context, w io.Writer, addr string, undo bool) {
	mirror := dockerMirrorURL(addr)

	if !isTerminalWriter(w) {
		printScript(w, dockerScript(ctx, mirror, undo))

		return
	}

	_, _ = dockerGuide(ctx, mirror, undo).WriteTo(w)
}

// dockerGuide returns the guidance printDockerInstructions prints on a TTY.
func dockerGuide(ctx context.Context, mirror string, undo bool) *guide {
	g := &guide{}
	daemonJSONPaths := []string{
		"/etc/docker/daemon.json                       (Docker packages)",
		"/var/snap/docker/current/config/daemon.json   (Docker snap)",
	}
	restart := "systemctl restart docker                      (or: snap restart docker)"

	if undo {
		g.para(fmt.Sprintf(l10n.D.Tr(ctx, "To stop the Docker daemon from using pkgproxy, remove %s from the \"registry-mirrors\" list in its daemon.json and restart it:"), mirror))
		g.code(daemonJSONPaths...)
		g.code(restart)
		g.para(l10n.D.Tr(ctx, "Piping this command's output to \"sudo sh\" does that for you."))

		return g
	}

	g.para(l10n.D.Tr(ctx, "To cache images pulled from Docker Hub with pkgproxy, add it to the Docker daemon's registry mirrors, in daemon.json:"))
	g.code(daemonJSONPaths...)
	g.code("{", fmt.Sprintf(`  "registry-mirrors": [%s]`, mustQuoteJSON(mirror)), "}")
	g.para(l10n.D.Tr(ctx, "then restart the daemon:"))
	g.code(restart)
	g.para(l10n.D.Tr(ctx, "Piping this command's output to \"sudo sh\" does both for you, keeping the other settings in an existing daemon.json."))
	g.para(l10n.D.Tr(ctx, "Only Docker Hub images are cached: Docker's registry-mirrors setting covers no other registry, so other images download directly. Private images are not cached; Docker fetches them from Docker Hub itself."))

	return g
}
