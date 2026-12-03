#!/usr/bin/env node
// The guard only fires when this file is the process entry point, so the
// test fails if the /usr/bin command loads it any other way.
if (require.main === module) {
  require("./index.js")().then(console.log);
}
