// Bearer tokens map to users. NOTES_TOKENS holds "token:user" pairs separated by commas.
function loadTokens(spec = process.env.NOTES_TOKENS || "") {
  const tokens = new Map();
  for (const pair of spec.split(",")) {
    const [token, user] = pair.split(":");
    if (token && user) tokens.set(token.trim(), user.trim());
  }
  return tokens;
}

function userFor(req, tokens) {
  const m = /^Bearer (\S+)$/.exec(req.headers["authorization"] || "");
  return m ? tokens.get(m[1]) || null : null;
}

// Every signed-in user reads every note; only the owner changes one.
function canEdit(user, note) {
  return note.owner === user;
}

module.exports = { loadTokens, userFor, canEdit };
