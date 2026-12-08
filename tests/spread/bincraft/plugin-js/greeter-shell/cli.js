#!/usr/bin/env -S node --no-warnings
// Node only takes the option of the first line on its command line, so the
// /usr/bin command of this file is a shell script. The guard checks that the
// file is the process entry point all the same.
if (require.main === module) {
  console.log(
    "hello from greeter-shell",
    process.execArgv.join(" "),
    JSON.stringify(process.argv.slice(2)),
  );
}
