function greeting(name) {
  return `Hello, ${name || "world"}!`;
}

module.exports = { greeting };
