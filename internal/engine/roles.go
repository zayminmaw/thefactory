package engine

import (
	"encoding/json"

	"thefactory/internal/backend"
	"thefactory/internal/config"
	"thefactory/internal/store"
)

// Role names (also used in runs.role and card backend overrides).
const (
	RoleSpecChecker  = "spec_checker"
	RolePlanner      = "planner"
	RoleTestAuthor   = "test_author"
	RoleImplementer  = "implementer"
	RoleFixer        = "fixer"
	RoleReviewer     = "reviewer"
	RoleRelease      = "release"
	RoleLibrarian    = "librarian"
	RoleTicketWriter = "ticket_writer"
	RoleOnboard      = "onboard"
	RoleAnswerer     = "answerer"
)

type roleDef struct {
	Skill  string
	Tools  string
	Schema json.RawMessage
}

var roles = map[string]roleDef{
	RoleSpecChecker:  {"factory-spec-check", backend.ToolsReadOnly, schemaSpec},
	RolePlanner:      {"factory-plan", backend.ToolsReadOnly, schemaPlan},
	RoleTestAuthor:   {"factory-author-tests", backend.ToolsEditBash, schemaTests},
	RoleImplementer:  {"factory-implement", backend.ToolsEditBash, schemaImplement},
	RoleFixer:        {"factory-fix-ci", backend.ToolsEditBash, schemaFix},
	RoleReviewer:     {"factory-review", backend.ToolsReadOnly, schemaReview},
	RoleRelease:      {"factory-release", backend.ToolsReadOnly, schemaRelease},
	RoleLibrarian:    {"factory-librarian", backend.ToolsEdit, schemaLibrarian},
	RoleTicketWriter: {"factory-write-tickets", backend.ToolsReadOnly, schemaTickets},
	RoleOnboard:      {"factory-onboard", backend.ToolsReadOnly, schemaOnboard},
	RoleAnswerer:     {"factory-answer", backend.ToolsReadOnly, schemaAnswer},
}

// roleConfig returns the factory.yaml settings for a role.
func roleConfig(cfg config.Project, role string) config.Role {
	if role == RoleOnboard {
		role = RolePlanner
	}
	if r, ok := cfg.Roles.ByName()[role]; ok {
		return *r
	}
	return config.Role{Backend: "claude", Tier: "mid", MaxTurns: 50}
}

// Structured outputs. Every property is required (OpenAI strict mode needs
// that); optional values use empty strings or arrays.

var schemaAnswer = json.RawMessage(`{
 "type":"object",
 "properties":{
  "status":{"type":"string","enum":["answered","needs_human"]},
  "summary":{"type":"string","description":"With needs_human: why only the human can answer."},
  "answers":{"type":"array","items":{"type":"object","properties":{"question":{"type":"string"},"answer":{"type":"string"}},"required":["question","answer"]}}
 },
 "required":["status","summary","answers"]}`)

var schemaSpec = json.RawMessage(`{
 "type":"object",
 "properties":{
  "status":{"type":"string","enum":["pass","questions"]},
  "summary":{"type":"string"},
  "questions":{"type":"array","items":{"type":"string"}}
 },
 "required":["status","summary","questions"]}`)

var schemaPlan = json.RawMessage(`{
 "type":"object",
 "properties":{
  "summary":{"type":"string"},
  "approach":{"type":"string","description":"The plan in Markdown: design, steps and anything the implementer must know."},
  "steps":{"type":"array","items":{"type":"string"}},
  "files":{"type":"array","items":{"type":"string"},"description":"Repo-relative paths the change will create, edit or delete."},
  "test_plan":{"type":"array","items":{"type":"string"}},
  "ac_coverage":{"type":"array","items":{"type":"object","properties":{"ac":{"type":"string"},"how":{"type":"string"}},"required":["ac","how"]}},
  "risk_tier":{"type":"string","enum":["low","medium","high"]},
  "risk_reasons":{"type":"array","items":{"type":"string"}},
  "questions":{"type":"array","items":{"type":"string"}}
 },
 "required":["summary","approach","steps","files","test_plan","ac_coverage","risk_tier","risk_reasons","questions"]}`)

var schemaTests = json.RawMessage(`{
 "type":"object",
 "properties":{
  "summary":{"type":"string"},
  "tests":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string"},"ac_ids":{"type":"array","items":{"type":"string"}}},"required":["path","ac_ids"]}}
 },
 "required":["summary","tests"]}`)

var schemaImplement = json.RawMessage(`{
 "type":"object",
 "properties":{
  "summary":{"type":"string"},
  "notes_for_fixer":{"type":"string","description":"Anything a later fixer should know. The reviewer never sees this."},
  "questions":{"type":"array","items":{"type":"string"}}
 },
 "required":["summary","notes_for_fixer","questions"]}`)

var schemaFix = json.RawMessage(`{
 "type":"object",
 "properties":{
  "summary":{"type":"string"},
  "root_cause":{"type":"string"},
  "questions":{"type":"array","items":{"type":"string"}}
 },
 "required":["summary","root_cause","questions"]}`)

var schemaReview = json.RawMessage(`{
 "type":"object",
 "properties":{
  "verdict":{"type":"string","enum":["pass","fail"]},
  "summary":{"type":"string"},
  "findings":{"type":"array","items":{"type":"object","properties":{
    "file":{"type":"string"},"line":{"type":"integer"},
    "severity":{"type":"string","enum":["blocker","major","minor","nit"]},
    "ac":{"type":"string","description":"AC id this relates to, or empty"},
    "title":{"type":"string"},"detail":{"type":"string"}},
    "required":["file","line","severity","ac","title","detail"]}},
  "ac_results":{"type":"array","items":{"type":"object","properties":{
    "ac":{"type":"string"},"status":{"type":"string","enum":["met","not_met","unclear"]},"evidence":{"type":"string"}},
    "required":["ac","status","evidence"]}}
 },
 "required":["verdict","summary","findings","ac_results"]}`)

var schemaRelease = json.RawMessage(`{
 "type":"object",
 "properties":{
  "category":{"type":"string","enum":["Added","Changed","Deprecated","Removed","Fixed","Security"]},
  "entry":{"type":"string","description":"One changelog line, without the leading dash."}
 },
 "required":["category","entry"]}`)

var schemaLibrarian = json.RawMessage(`{
 "type":"object",
 "properties":{
  "title":{"type":"string"},
  "rationale":{"type":"string"},
  "files_changed":{"type":"array","items":{"type":"string"}}
 },
 "required":["title","rationale","files_changed"]}`)

var schemaTickets = json.RawMessage(`{
 "type":"object",
 "properties":{
  "reply":{"type":"string","description":"Your chat message to the person."},
  "project_md":{"type":"string","description":"Draft .factory/memory/project.md, or empty if unchanged."},
  "initializer":{"type":"object","description":"Greenfield only: the stack for the initializer card. Empty stack and [] leave the card unchanged.","properties":{
    "stack":{"type":"string"},
    "acceptance_criteria":{"type":"array","items":{"type":"object","properties":{"given":{"type":"string"},"when":{"type":"string"},"then":{"type":"string"}},"required":["given","when","then"]}}},
    "required":["stack","acceptance_criteria"]},
  "cards":{"type":"array","items":{"type":"object","properties":{
    "title":{"type":"string"},"description":{"type":"string"},
    "type":{"type":"string","enum":["feature","bug","chore","spike"]},
    "priority":{"type":"integer"},
    "acceptance_criteria":{"type":"array","items":{"type":"object","properties":{"given":{"type":"string"},"when":{"type":"string"},"then":{"type":"string"}},"required":["given","when","then"]}},
    "blocked_by_titles":{"type":"array","items":{"type":"string"}},
    "image_ids":{"type":"array","items":{"type":"integer"},"description":"Ids of the chat's attached images this card needs (see Attached images in the context pack); [] for none."}},
    "required":["title","description","type","priority","acceptance_criteria","blocked_by_titles","image_ids"]}}
 },
 "required":["reply","project_md","initializer","cards"]}`)

var schemaOnboard = json.RawMessage(`{
 "type":"object",
 "properties":{
  "summary":{"type":"string"},
  "languages":{"type":"array","items":{"type":"string"}},
  "package_manager":{"type":"string"},
  "commands":{"type":"object","properties":{
    "setup":{"type":"string"},"lint":{"type":"string"},"typecheck":{"type":"string"},"test":{"type":"string"},
    "test_related":{"type":"string"},"build":{"type":"string"},"e2e":{"type":"string"}},
    "required":["setup","lint","typecheck","test","test_related","build","e2e"]},
  "preview":{"type":"object","properties":{"start":{"type":"string"},"ready_url":{"type":"string"},"smoke":{"type":"array","items":{"type":"string"}}},
    "required":["start","ready_url","smoke"]},
  "high_paths":{"type":"array","items":{"type":"string"}},
  "memory":{"type":"object","properties":{"project_md":{"type":"string"},"architecture_md":{"type":"string"},"conventions_md":{"type":"string"}},
    "required":["project_md","architecture_md","conventions_md"]},
  "existing_instructions":{"type":"array","items":{"type":"string"}}
 },
 "required":["summary","languages","package_manager","commands","preview","high_paths","memory","existing_instructions"]}`)

// Typed views of the structured outputs.

type specOut struct {
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

type planOut struct {
	Summary    string   `json:"summary"`
	Approach   string   `json:"approach"`
	Steps      []string `json:"steps"`
	Files      []string `json:"files"`
	TestPlan   []string `json:"test_plan"`
	ACCoverage []struct {
		AC  string `json:"ac"`
		How string `json:"how"`
	} `json:"ac_coverage"`
	RiskTier    string   `json:"risk_tier"`
	RiskReasons []string `json:"risk_reasons"`
}

type implementOut struct {
	Summary       string `json:"summary"`
	NotesForFixer string `json:"notes_for_fixer"`
}

type fixOut struct {
	Summary   string `json:"summary"`
	RootCause string `json:"root_cause"`
}

type Finding struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	AC       string `json:"ac"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

type reviewOut struct {
	Verdict   string    `json:"verdict"`
	Summary   string    `json:"summary"`
	Findings  []Finding `json:"findings"`
	ACResults []struct {
		AC       string `json:"ac"`
		Status   string `json:"status"`
		Evidence string `json:"evidence"`
	} `json:"ac_results"`
}

// Passed applies the factory's rule: fail on a fail verdict, any blocker or
// major finding, or an AC marked not met.
func (r reviewOut) Passed() bool {
	if r.Verdict != "pass" {
		return false
	}
	for _, f := range r.Findings {
		if f.Severity == "blocker" || f.Severity == "major" {
			return false
		}
	}
	for _, a := range r.ACResults {
		if a.Status == "not_met" {
			return false
		}
	}
	return true
}

type releaseOut struct {
	Category string `json:"category"`
	Entry    string `json:"entry"`
}

type librarianOut struct {
	Title        string   `json:"title"`
	Rationale    string   `json:"rationale"`
	FilesChanged []string `json:"files_changed"`
}

// ticketAC is a criterion as the Ticket Writer returns it. It is kept apart
// from store.AC so agent output cannot set ids or the locked flag.
type ticketAC struct {
	Given string `json:"given"`
	When  string `json:"when"`
	Then  string `json:"then"`
}

func (a ticketAC) toStore() store.AC { return store.AC{Given: a.Given, When: a.When, Then: a.Then} }

type TicketCard struct {
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	Type            string     `json:"type"`
	Priority        int        `json:"priority"`
	AC              []ticketAC `json:"acceptance_criteria"`
	BlockedByTitles []string   `json:"blocked_by_titles"`
	// ImageIDs are the idea chat's images the card should carry.
	ImageIDs []int64 `json:"image_ids"`
}

type ticketsOut struct {
	Reply       string `json:"reply"`
	ProjectMD   string `json:"project_md"`
	Initializer struct {
		Stack string     `json:"stack"`
		AC    []ticketAC `json:"acceptance_criteria"`
	} `json:"initializer"`
	Cards []TicketCard `json:"cards"`
}

type OnboardOut struct {
	Summary        string   `json:"summary"`
	Languages      []string `json:"languages"`
	PackageManager string   `json:"package_manager"`
	Commands       struct {
		Setup       string `json:"setup"`
		Lint        string `json:"lint"`
		Typecheck   string `json:"typecheck"`
		Test        string `json:"test"`
		TestRelated string `json:"test_related"`
		Build       string `json:"build"`
		E2E         string `json:"e2e"`
	} `json:"commands"`
	Preview struct {
		Start    string   `json:"start"`
		ReadyURL string   `json:"ready_url"`
		Smoke    []string `json:"smoke"`
	} `json:"preview"`
	HighPaths []string `json:"high_paths"`
	Memory    struct {
		ProjectMD      string `json:"project_md"`
		ArchitectureMD string `json:"architecture_md"`
		ConventionsMD  string `json:"conventions_md"`
	} `json:"memory"`
	ExistingInstructions []string `json:"existing_instructions"`
}
