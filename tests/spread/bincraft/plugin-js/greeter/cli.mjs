#!/usr/bin/env node
// The usual guard of an ES module: it only fires when this file is what Node
// was asked to run.
import { realpathSync } from "node:fs";
import { fileURLToPath } from "node:url";
import greet from "./index.js";

if (realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) {
  console.log(await greet(), JSON.stringify(process.argv.slice(2)));
}
