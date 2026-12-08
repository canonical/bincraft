// greeter-dep is not vendored. It is imported rather than required: Ubuntu's
// node also looks for a required package in /usr/share/nodejs, while an import
// only resolves through node_modules, where the slice declares a symlink.
module.exports = async () => {
  const { default: dep } = await import("greeter-dep");
  return `hello from greeter via ${dep()}, ${require("./built.js")}`;
};
