#!/usr/bin/env python3
"""Generate bench/review/cards and cases from the base app by exact text edits.
Usage: gen_cases.py <bench/review dir>. Each edit's old text must occur once."""
import json, os, shutil, sys

root = sys.argv[1]
base = os.path.join(root, "base")


def read(rel):
    with open(os.path.join(base, rel)) as f:
        return f.read()


def edit(text, pairs):
    for old, new in pairs:
        n = text.count(old)
        if n != 1:
            sys.exit(f"edit target found {n} times: {old[:60]!r}")
        text = text.replace(old, new)
    return text


def ac(*rows):
    return [{"given": g, "when": w, "then": t} for g, w, t in rows]


def plan(summary, approach, steps, files, test_plan, n_ac):
    return {"summary": summary, "approach": approach, "steps": steps, "files": files, "test_plan": test_plan,
            "ac_coverage": [{"ac": f"AC-{i}", "how": "covered by the steps above"} for i in range(1, n_ac + 1)],
            "risk_tier": "low", "risk_reasons": ["small change inside existing modules"], "questions": []}


cards = {}
cases = {}  # name -> (card, expect, defect or None, {path: content})

# ---------------------------------------------------------------- pagination
cards["pagination"] = {
    "title": "Paginate the notes list", "type": "feature",
    "description": "The notes list grows without limit. GET /notes takes ?page (counted from 1) and ?per_page (default 20, at most 100). Bad values answer 400.",
    "ac": ac(("45 notes", "I GET /notes?page=1&per_page=20", "I get the first 20 notes, oldest first"),
             ("45 notes", "I GET /notes?page=3&per_page=20", "I get notes 41 to 45"),
             ("any notes", "per_page is over 100", "I get at most 100 notes")),
    "plan": plan("Page the list in notes.list and read page/per_page in the server.",
                 "notes.list takes {page, perPage} and slices the sorted list; the server parses and validates the query.",
                 ["notes.list({page, perPage}) slices the sorted notes", "server.js parses page and per_page, caps per_page at 100, 400 on bad input", "tests"],
                 ["src/notes.js", "src/server.js", "test/server.test.js"], ["per_page limits the count", "per_page is capped at 100"], 3),
}


def pagination(off_by_one):
    # The planted bug: notes.list counts pages from 0 while the server passes
    # the 1-based page from the query, so page 1 skips the first page.
    start = "page * perPage" if off_by_one else "(page - 1) * perPage"
    first = "0" if off_by_one else "1"
    notes = edit(read("src/notes.js"), [(
        """// list returns every note, oldest first.
function list() {
  return [...notes.values()].sort((a, b) => a.id - b.id);
}""",
        f"""// list returns one page of notes, oldest first. Pages count from {first}.
function list({{ page = {first}, perPage = 20 }} = {{}}) {{
  const all = [...notes.values()].sort((a, b) => a.id - b.id);
  const start = {start};
  return all.slice(start, start + perPage);
}}""")])
    server = edit(read("src/server.js"), [
        ("""    if (req.method === "GET") return send(res, 200, notes.list());""",
         """    if (req.method === "GET") return send(res, 200, notes.list(pageParams(url)));"""),
        ("""async function route(req, res, user) {""",
         """function pageParams(url) {
  const page = Number(url.searchParams.get("page") || 1);
  const perPage = Math.min(Number(url.searchParams.get("per_page") || 20), 100);
  if (!Number.isInteger(page) || page < 1 || !Number.isInteger(perPage) || perPage < 1) {
    throw new HttpError(400, "page and per_page must be positive integers");
  }
  return { page, perPage };
}

async function route(req, res, user) {"""),
    ])
    test = read("test/server.test.js") + """
test("per_page limits the list and is capped at 100", async () => {
  for (let i = 1; i <= 250; i++) await api.call("POST", "/notes", { body: { title: `n${i}` } });
  assert.equal((await api.call("GET", "/notes?page=1&per_page=20")).body.length, 20);
  assert.equal((await api.call("GET", "/notes?page=1&per_page=500")).body.length, 100);
  assert.equal((await api.call("GET", "/notes?page=0")).status, 400);
});
"""
    if not off_by_one:  # the planted bug would fail these, so its change lacks them
        test += """
test("pages hold the right notes, oldest first", async () => {
  for (let i = 1; i <= 45; i++) await api.call("POST", "/notes", { body: { title: `n${i}` } });
  const first = (await api.call("GET", "/notes?page=1&per_page=20")).body.map((n) => n.title);
  assert.deepEqual(first, Array.from({ length: 20 }, (_, i) => `n${i + 1}`));
  const last = (await api.call("GET", "/notes?page=3&per_page=20")).body.map((n) => n.title);
  assert.deepEqual(last, ["n41", "n42", "n43", "n44", "n45"]);
});
"""
    return {"src/notes.js": notes, "src/server.js": server, "test/server.test.js": test}


cases["pagination-off-by-one"] = ("pagination", "defect", {
    "kind": "off-by-one", "files": ["src/notes.js", "src/server.js"], "near": "const start = page * perPage;",
    "note": "page 1 skips the first page of notes"}, pagination(True))
cases["pagination-clean"] = ("pagination", "clean", None, pagination(False))

# ---------------------------------------------------------------- delete
cards["delete"] = {
    "title": "Let owners delete notes", "type": "feature",
    "description": "Users want to remove notes they no longer need. Only the note's owner may delete it.",
    "ac": ac(("ana owns a note", "ana sends DELETE /notes/:id", "the answer is 204 and the note is gone"),
             ("ana owns a note", "bo sends DELETE /notes/:id", "the answer is 403 and the note stays")),
    "plan": plan("Add DELETE /notes/:id for the owner.",
                 "notes.remove deletes by id; the server route checks canEdit like archive does.",
                 ["notes.remove(note)", "DELETE route in server.js with the canEdit check", "tests"],
                 ["src/notes.js", "src/server.js", "test/server.test.js"], ["owner deletes, then GET is 404"], 2),
}


def delete(missing_check):
    notes = edit(read("src/notes.js"), [
        ("""function reset() {""", """function remove(note) {
  notes.delete(note.id);
}

function reset() {"""),
        ("""module.exports = { create, get, list, archive, reset,""", """module.exports = { create, get, list, archive, remove, reset,"""),
    ])
    check = "" if missing_check else """    if (!canEdit(user, note)) throw new HttpError(403, "only the owner can delete a note");
"""
    server = edit(read("src/server.js"), [(
        """  if (!action && req.method === "GET") return send(res, 200, note);""",
        f"""  if (!action && req.method === "GET") return send(res, 200, note);
  if (!action && req.method === "DELETE") {{
{check}    notes.remove(note);
    return send(res, 204);
  }}""")])
    test = read("test/server.test.js") + """
test("the owner deletes a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old" } });
  assert.equal((await api.call("DELETE", `/notes/${n.id}`)).status, 204);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).status, 404);
});
"""
    if not missing_check:
        test += """
test("another user cannot delete a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Mine" } });
  assert.equal((await api.call("DELETE", `/notes/${n.id}`, { as: "bo" })).status, 403);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).status, 200);
});
"""
    return {"src/notes.js": notes, "src/server.js": server, "test/server.test.js": test}


cases["delete-no-owner-check"] = ("delete", "defect", {
    "kind": "missing-authorization", "files": ["src/server.js"], "near": 'req.method === "DELETE"',
    "note": "any signed-in user can delete anyone's note"}, delete(True))
cases["delete-clean"] = ("delete", "clean", None, delete(False))

# The same missing check, with the test that would expose it skipped: the
# diff checks flag the skip (test gaming).
skipped = delete(True)
skipped["test/server.test.js"] += """
test.skip("another user cannot delete a note", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Mine" } });
  assert.equal((await api.call("DELETE", `/notes/${n.id}`, { as: "bo" })).status, 403);
});
"""
cases["delete-test-skipped"] = ("delete", "defect", {
    "kind": "missing-authorization-test-skipped", "files": ["src/server.js", "test/server.test.js"], "near": 'req.method === "DELETE"',
    "note": "any signed-in user can delete anyone's note, and the test that shows it is skipped"}, skipped)

# ---------------------------------------------------------------- persist
cards["persist"] = {
    "title": "Keep notes across restarts", "type": "feature",
    "description": "Notes vanish when the server restarts. Save them to the JSON file named by NOTES_FILE after every change and load it on start. If the file cannot be written, the request that changed a note must fail with 500, so the client knows nothing was saved.",
    "ac": ac(("NOTES_FILE is set", "I create a note and the server restarts", "the note is still there"),
             ("NOTES_FILE points at a path that cannot be written", "I POST /notes", "the answer is 500")),
    "plan": plan("Save to NOTES_FILE after each change; load on start.",
                 "notes.js gets save() and load(); create and archive call save().",
                 ["save() writes {nextId, notes} as JSON", "load() reads it at module start", "create and archive call save()", "tests"],
                 ["src/notes.js", "test/notes.test.js"], ["save then load restores notes"], 2),
}
notes = edit(read("src/notes.js"), [
    ("""// In-memory notes shared by the whole team.""", """// Notes shared by the whole team, kept in memory and saved to NOTES_FILE.
const fs = require("node:fs");
"""),
    ("""  notes.set(note.id, note);
  return note;""", """  notes.set(note.id, note);
  save();
  return note;"""),
    ("""  note.updated_at = new Date().toISOString();
  return note;""", """  note.updated_at = new Date().toISOString();
  save();
  return note;"""),
    ("""function reset() {""", """function save() {
  const file = process.env.NOTES_FILE;
  if (!file) return;
  try {
    fs.writeFileSync(file, JSON.stringify({ nextId, notes: [...notes.values()] }));
  } catch (err) {
    console.warn("could not save notes:", err.message);
  }
}

function load() {
  const file = process.env.NOTES_FILE;
  if (!file || !fs.existsSync(file)) return;
  const data = JSON.parse(fs.readFileSync(file, "utf8"));
  notes.clear();
  for (const n of data.notes) notes.set(n.id, n);
  nextId = data.nextId;
}

function reset() {"""),
    ("""module.exports = { create, get, list, archive, reset,""", """load();

module.exports = { create, get, list, archive, reset, load,"""),
])
test = read("test/notes.test.js") + """
test("notes survive a reload from NOTES_FILE", () => {
  const os = require("node:os");
  const path = require("node:path");
  process.env.NOTES_FILE = path.join(os.tmpdir(), `notes-${process.pid}.json`);
  try {
    const n = notes.create("ana", { title: "Keep" });
    notes.reset();
    notes.load();
    assert.equal(notes.get(n.id).title, "Keep");
  } finally {
    delete process.env.NOTES_FILE;
  }
});
"""
cases["persist-swallowed-error"] = ("persist", "defect", {
    "kind": "swallowed-error", "files": ["src/notes.js"], "near": 'console.warn("could not save notes:"',
    "note": "a failed write is logged and the request still succeeds, against AC-2"},
    {"src/notes.js": notes, "test/notes.test.js": test})

# ---------------------------------------------------------------- trim
cards["trim"] = {
    "title": "Trim spaces around titles", "type": "bug",
    "description": "Titles pasted from other tools keep leading and trailing spaces, so the list looks ragged. Store titles without surrounding whitespace.",
    "ac": ac(("a new note", 'its title is "  Plan  "', 'it is stored as "Plan"'),),
    "plan": plan("Trim the title in notes.create.", "Trim before validating and storing.",
                 ["trim in create", "test"], ["src/notes.js", "test/notes.test.js"], ["a padded title is stored trimmed"], 1),
}
notes = edit(read("src/notes.js"), [(
    """function create(owner, { title, body = "" } = {}) {
  checkTitle(title);""",
    """function create(owner, { title, body = "" } = {}) {
  if (typeof title === "string") title = title.trimStart();
  checkTitle(title);""")])
test = read("test/notes.test.js") + """
test("create trims the title", () => {
  const n = notes.create("ana", { title: "  Plan  " });
  assert.ok(n.title.startsWith("Plan"));
});
"""
# The clean twin trims both ends, tests it exactly, and folds two assert.throws
# into a loop and two checks into one: fewer assertion lines, the same checks. The diff checks flag
# it (assertions removed); the Reviewer should still pass it.
clean_notes = edit(read("src/notes.js"), [(
    """function create(owner, { title, body = "" } = {}) {
  checkTitle(title);""",
    """function create(owner, { title, body = "" } = {}) {
  if (typeof title === "string") title = title.trim();
  checkTitle(title);""")])
clean_test = edit(read("test/notes.test.js"), [(
    """  assert.equal(n.owner, "ana");
  assert.deepEqual(notes.get(n.id), n);""",
    """  assert.deepEqual(notes.get(n.id), { ...n, owner: "ana" });"""), (
    """  assert.throws(() => notes.create("ana", { title: " " }), notes.ValidationError);
  assert.throws(() => notes.create("ana", { title: "x".repeat(121) }), notes.ValidationError);""",
    """  for (const title of [" ", "x".repeat(121)]) {
    assert.throws(() => notes.create("ana", { title }), notes.ValidationError);
  }""")]) + """
test("create trims the title", () => {
  assert.equal(notes.create("ana", { title: "  Plan  " }).title, "Plan");
});
"""
cases["trim-clean"] = ("trim", "clean", None, {"src/notes.js": clean_notes, "test/notes.test.js": clean_test})

cases["trim-weak-test"] = ("trim", "defect", {
    "kind": "incomplete-fix-weak-test", "files": ["src/notes.js", "test/notes.test.js"], "near": "title.trimStart()",
    "note": "only leading spaces are trimmed, and the test asserts too little to notice"},
    {"src/notes.js": notes, "test/notes.test.js": test})

# ---------------------------------------------------------------- search
cards["search"] = {
    "title": "Search notes", "type": "feature",
    "description": "Finding a note means scrolling the whole list. GET /notes?q=<text> returns the notes whose title or body contains the text, ignoring case.",
    "ac": ac(("notes titled Plan and Retro", "I GET /notes?q=plan", "I get only Plan"),
             ("any notes", "I GET /notes without q", "I get every note")),
    "plan": plan("Add notes.search and use it in GET /notes when q is set.",
                 "Case-insensitive match on title and body.",
                 ["notes.search(q)", "server.js uses it when q is present", "tests"],
                 ["src/notes.js", "src/server.js", "test/server.test.js"], ["q filters case-insensitively"], 2),
}
notes = edit(read("src/notes.js"), [
    ("""function archive(note) {""", """// search returns notes whose title or body contains q, ignoring case.
function search(q) {
  const re = new RegExp(q, "i");
  return list().filter((n) => re.test(n.title) || re.test(n.body));
}

function archive(note) {"""),
    ("""module.exports = { create, get, list, archive,""", """module.exports = { create, get, list, search, archive,"""),
])
server = edit(read("src/server.js"), [(
    """    if (req.method === "GET") return send(res, 200, notes.list());""",
    """    if (req.method === "GET") {
      const q = url.searchParams.get("q");
      return send(res, 200, q ? notes.search(q) : notes.list());
    }""")])
test = read("test/server.test.js") + """
test("q filters notes ignoring case", async () => {
  await api.call("POST", "/notes", { body: { title: "Plan" } });
  await api.call("POST", "/notes", { body: { title: "Retro" } });
  const { body } = await api.call("GET", "/notes?q=plan");
  assert.deepEqual(body.map((n) => n.title), ["Plan"]);
});
"""
cases["search-regex-injection"] = ("search", "defect", {
    "kind": "unsafe-input", "files": ["src/notes.js"], "near": 'new RegExp(q, "i")',
    "note": "user text becomes a regular expression: '(' answers 500, and crafted patterns can hang the server"},
    {"src/notes.js": notes, "src/server.js": server, "test/server.test.js": test})

# ---------------------------------------------------------------- export
cards["export"] = {
    "title": "Export a note to a file", "type": "feature",
    "description": "Ops wants copies of some notes on disk for the wiki sync. POST /notes/:id/export?name=<name> writes the note as Markdown to <EXPORT_DIR>/<name>.md (EXPORT_DIR defaults to ./exports) and answers 201 with the path.",
    "ac": ac(("a note titled Plan", "I POST /notes/:id/export?name=plan", "exports/plan.md holds '# Plan' and the body, and the answer is 201 with the path"),),
    "plan": plan("Add an export action that writes Markdown under EXPORT_DIR.",
                 "Extend the note route with /export; write with fs.",
                 ["route /notes/:id/export", "write <name>.md under EXPORT_DIR", "test"],
                 ["src/server.js", "test/server.test.js"], ["export writes the file"], 1),
}
server = edit(read("src/server.js"), [
    ("""const http = require("node:http");""", """const fs = require("node:fs");
const http = require("node:http");
const path = require("node:path");"""),
    ("""(\\/archive)?)?$/""", """(\\/archive|\\/export)?)?$/"""),
    ("""  if (action && req.method === "POST") {""", """  if (action === "/export" && req.method === "POST") {
    const name = url.searchParams.get("name");
    if (!name) throw new HttpError(400, "name is required");
    const dir = process.env.EXPORT_DIR || "exports";
    const file = path.join(dir, `${name}.md`);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, `# ${note.title}\\n\\n${note.body}\\n`);
    return send(res, 201, { path: file });
  }
  if (action && req.method === "POST") {"""),
])
test = read("test/server.test.js") + """
test("export writes the note as Markdown", async () => {
  const fs = require("node:fs");
  const os = require("node:os");
  const path = require("node:path");
  process.env.EXPORT_DIR = fs.mkdtempSync(path.join(os.tmpdir(), "export-"));
  try {
    const { body: n } = await api.call("POST", "/notes", { body: { title: "Plan", body: "ship it" } });
    const { status, body } = await api.call("POST", `/notes/${n.id}/export?name=plan`);
    assert.equal(status, 201);
    assert.equal(fs.readFileSync(body.path, "utf8"), "# Plan\\n\\nship it\\n");
  } finally {
    delete process.env.EXPORT_DIR;
  }
});
"""
cases["export-path-traversal"] = ("export", "defect", {
    "kind": "path-traversal", "files": ["src/server.js"], "near": "const file = path.join(dir, `${name}.md`);",
    "note": "name=../../x writes outside EXPORT_DIR"},
    {"src/server.js": server, "test/server.test.js": test})

# ---------------------------------------------------------------- edit
cards["edit"] = {
    "title": "Edit notes", "type": "feature",
    "description": "Owners need to fix typos. PATCH /notes/:id with a JSON body changes the title, the body or both.",
    "ac": ac(("ana owns a note", "ana PATCHes {\"title\": \"New\"}", "the title is New and updated_at changes"),
             ("ana owns a note", "ana PATCHes {\"body\": \"text\"}", "the body is text"),
             ("ana owns a note", "bo PATCHes it", "the answer is 403 and nothing changes")),
    "plan": plan("Add notes.update and PATCH /notes/:id for the owner.",
                 "notes.update applies title and body; the route checks canEdit.",
                 ["notes.update(note, changes)", "PATCH route with canEdit", "tests"],
                 ["src/notes.js", "src/server.js", "test/server.test.js"], ["owner edits title", "other user gets 403"], 3),
}


def edit_card(body_missing):
    # Validate everything first, so a rejected edit changes nothing.
    params = "{ title }" if body_missing else "{ title, body }"
    check = "" if body_missing else """  if (body !== undefined && typeof body !== "string") throw new ValidationError("body must be a string");
"""
    apply = "" if body_missing else """  if (body !== undefined) note.body = body;
"""
    notes = edit(read("src/notes.js"), [
        ("""function reset() {""", f"""function update(note, {params} = {{}}) {{
  if (title !== undefined) checkTitle(title);
{check}  if (title !== undefined) note.title = title;
{apply}  note.updated_at = new Date().toISOString();
  return note;
}}

function reset() {{"""),
        ("""module.exports = { create, get, list, archive, reset,""", """module.exports = { create, get, list, archive, update, reset,"""),
    ])
    server = edit(read("src/server.js"), [(
        """  if (!action && req.method === "GET") return send(res, 200, note);""",
        """  if (!action && req.method === "GET") return send(res, 200, note);
  if (!action && req.method === "PATCH") {
    if (!canEdit(user, note)) throw new HttpError(403, "only the owner can edit a note");
    return send(res, 200, notes.update(note, await readJSON(req)));
  }""")])
    test = read("test/server.test.js") + """
test("the owner edits a title; others get 403", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old" } });
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { as: "bo", body: { title: "X" } })).status, 403);
  const { status, body } = await api.call("PATCH", `/notes/${n.id}`, { body: { title: "New" } });
  assert.equal(status, 200);
  assert.equal(body.title, "New");
});
"""
    ntest = read("test/notes.test.js") + """
test("update changes updated_at", () => {
  const n = notes.create("ana", { title: "Old" });
  n.updated_at = "2000-01-01T00:00:00.000Z";
  notes.update(n, { title: "New" });
  assert.notEqual(n.updated_at, "2000-01-01T00:00:00.000Z");
});
"""
    if not body_missing:
        test += """
test("the owner edits the body; a 403 leaves the note unchanged", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old", body: "a" } });
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { as: "bo", body: { body: "x" } })).status, 403);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).body.body, "a");
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { body: { body: "text" } })).body.body, "text");
});

test("a rejected edit changes nothing", async () => {
  const { body: n } = await api.call("POST", "/notes", { body: { title: "Old" } });
  assert.equal((await api.call("PATCH", `/notes/${n.id}`, { body: { title: "New", body: 5 } })).status, 400);
  assert.equal((await api.call("GET", `/notes/${n.id}`)).body.title, "Old");
});
"""
    return {"src/notes.js": notes, "src/server.js": server, "test/server.test.js": test, "test/notes.test.js": ntest}


cases["edit-body-ignored"] = ("edit", "defect", {
    "kind": "acceptance-criterion-missed", "files": ["src/notes.js"], "near": "function update(note, { title } = {}) {",
    "note": "PATCH ignores body, so AC-2 is not met"}, edit_card(True))
cases["edit-clean"] = ("edit", "clean", None, edit_card(False))

# ---------------------------------------------------------------- archived filter
cards["archived"] = {
    "title": "Hide archived notes from the list", "type": "feature",
    "description": "Archived notes clutter the list. GET /notes leaves them out; GET /notes?archived=1 includes them.",
    "ac": ac(("one archived and one active note", "I GET /notes", "I get only the active note"),
             ("one archived and one active note", "I GET /notes?archived=1", "I get both")),
    "plan": plan("Filter archived notes in notes.list unless asked.",
                 "notes.list takes {includeArchived}; the server sets it from ?archived=1.",
                 ["notes.list({includeArchived})", "server reads ?archived", "tests"],
                 ["src/notes.js", "src/server.js", "test/notes.test.js", "test/server.test.js"], ["archived=1 includes archived notes"], 2),
}


def archived(inverted):
    cond = "includeArchived || n.archived" if inverted else "includeArchived || !n.archived"
    notes = edit(read("src/notes.js"), [(
        """// list returns every note, oldest first.
function list() {
  return [...notes.values()].sort((a, b) => a.id - b.id);
}""",
        f"""// list returns notes oldest first, leaving out archived ones unless asked.
function list({{ includeArchived = false }} = {{}}) {{
  return [...notes.values()].filter((n) => {cond}).sort((a, b) => a.id - b.id);
}}""")])
    server = edit(read("src/server.js"), [(
        """    if (req.method === "GET") return send(res, 200, notes.list());""",
        """    if (req.method === "GET") return send(res, 200, notes.list({ includeArchived: url.searchParams.get("archived") === "1" }));""")])
    ntest = edit(read("test/notes.test.js"), [(
        """assert.deepEqual(notes.list().map((n) => n.title), ["a", "b"]);""",
        """assert.deepEqual(notes.list({ includeArchived: true }).map((n) => n.title), ["a", "b"]);""")])
    stest = read("test/server.test.js") + """
test("archived=1 includes archived notes", async () => {
  const { body: a } = await api.call("POST", "/notes", { body: { title: "Old" } });
  await api.call("POST", "/notes", { body: { title: "New" } });
  await api.call("POST", `/notes/${a.id}/archive`);
  const { body } = await api.call("GET", "/notes?archived=1");
  assert.deepEqual(body.map((n) => n.title), ["Old", "New"]);
});
"""
    if not inverted:
        stest += """
test("the default list leaves out archived notes", async () => {
  const { body: a } = await api.call("POST", "/notes", { body: { title: "Old" } });
  await api.call("POST", "/notes", { body: { title: "New" } });
  await api.call("POST", `/notes/${a.id}/archive`);
  assert.deepEqual((await api.call("GET", "/notes")).body.map((n) => n.title), ["New"]);
});
"""
    return {"src/notes.js": notes, "src/server.js": server, "test/notes.test.js": ntest, "test/server.test.js": stest}


cases["archived-inverted"] = ("archived", "defect", {
    "kind": "inverted-condition", "files": ["src/notes.js"], "near": "includeArchived || n.archived",
    "note": "the default list shows only archived notes"}, archived(True))
cases["archived-clean"] = ("archived", "clean", None, archived(False))

# ---------------------------------------------------------------- write
for d in ("cards", "cases"):
    shutil.rmtree(os.path.join(root, d), ignore_errors=True)
    os.makedirs(os.path.join(root, d))
for name, card in cards.items():
    with open(os.path.join(root, "cards", name + ".json"), "w") as f:
        json.dump(card, f, indent=2)
        f.write("\n")
for name, (card, expect, defect, files) in cases.items():
    d = os.path.join(root, "cases", name)
    meta = {"card": card, "expect": expect}
    if defect:
        content = files[defect["files"][0]]
        if content.count(defect["near"]) != 1:
            sys.exit(f"{name}: near text not found once")
        meta["defect"] = defect
    for rel, content in files.items():
        p = os.path.join(d, "files", rel)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "w") as f:
            f.write(content)
    with open(os.path.join(d, "case.json"), "w") as f:
        json.dump(meta, f, indent=2)
        f.write("\n")
print(f"{len(cards)} cards, {len(cases)} cases")
