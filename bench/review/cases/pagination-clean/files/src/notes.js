// In-memory notes shared by the whole team.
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
  return note;
}

function get(id) {
  return notes.get(Number(id)) || null;
}

// list returns one page of notes, oldest first. Pages count from 1.
function list({ page = 1, perPage = 20 } = {}) {
  const all = [...notes.values()].sort((a, b) => a.id - b.id);
  const start = (page - 1) * perPage;
  return all.slice(start, start + perPage);
}

function archive(note) {
  note.archived = true;
  note.updated_at = new Date().toISOString();
  return note;
}

function reset() {
  notes.clear();
  nextId = 1;
}

module.exports = { create, get, list, archive, reset, checkTitle, ValidationError, MAX_TITLE };
