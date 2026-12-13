// openapi-typescript 7 prints its output with the TypeScript 5 compiler API.
// TypeScript 7 (the native port, used here for type-checking) has no such JS
// API, so the generator gets its own TypeScript 5 instead of the peer.
module.exports = {
  hooks: {
    readPackage(pkg) {
      if (pkg.name === "openapi-typescript") {
        delete pkg.peerDependencies?.typescript;
        pkg.dependencies = { ...pkg.dependencies, typescript: "5.9.3" };
      }
      return pkg;
    },
  },
};
