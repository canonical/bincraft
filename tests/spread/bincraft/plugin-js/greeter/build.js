// The plugin runs this script without npm. greeter-dep is not in the build
// root: it resolves only if the plugin linked it into node_modules.
const fs = require("node:fs");
const name = require("greeter-dep")();
fs.writeFileSync("built.js", `module.exports = "built with ${name}";\n`);
