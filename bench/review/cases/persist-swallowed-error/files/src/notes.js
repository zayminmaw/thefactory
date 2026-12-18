// Notes shared by the whole team, kept in memory and saved to NOTES_FILE.
const fs = require("node:fs");

class ValidationError extends Error {}

const MAX_TITLE = 120;
let nextId = 1;
const notes = new Map();

function checkTitle(title) {
  if (typeof title !== "string" || title.trim() === "") throw new ValidationError("title is required");
  if (title.length > MAX_TITLE) throw new ValidationError(`title is longer than ${MAX_TITLE} characters`);
}

function create(owner, { title, body = "" } = {}) {
  checkTitle(title);
  if (typeof body !== "string") throw new ValidationError("body must be a string");
  const now = new Date().toISOString();
  const note = { id: nextId++, owner, title, body, archived: false, created_at: now, updated_at: now };
  notes.set(note.id, note);
  save();
  return note;
}

function get(id) {
  return notes.get(Number(id)) || null;
}

// list returns every note, oldest first.
function list() {
  return [...notes.values()].sort((a, b) => a.id - b.id);
}

function archive(note) {
  note.archived = true;
  note.updated_at = new Date().toISOString();
  save();
  return note;
}

function save() {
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

function reset() {
  notes.clear();
  nextId = 1;
}

load();

module.exports = { create, get, list, archive, reset, load, checkTitle, ValidationError, MAX_TITLE };
