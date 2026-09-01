// greeter-dep is not vendored; it must resolve from /usr/share/nodejs at
// runtime through the NODE_PATH the wrapper sets.
module.exports = () => "hello from greeter via " + require("greeter-dep")();
