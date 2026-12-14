package config

import (
	"strings"
	"testing"
)

func TestAppServices(t *testing.T) {
	p, err := ParseProject([]byte("version: 1\npreview:\n  start: node server.js --port {port}\n"))
	if err != nil {
		t.Fatal(err)
	}
	svcs, app := p.AppServices()
	if app != "app" || len(svcs) != 1 || svcs[0].ReadyURL != "http://localhost:{port}/" {
		t.Fatalf("fallback: %q %+v", app, svcs)
	}
	p, err = ParseProject([]byte(`version: 1
preview: { start: ignored }
run:
  services:
    - { name: api, command: "go run ./api", ready_url: "http://localhost:{port}/health" }
    - { name: web, command: "pnpm dev --port {port}", env: { API_URL: "http://localhost:{port.api}" } }
`))
	if err != nil {
		t.Fatal(err)
	}
	svcs, app = p.AppServices()
	if app != "web" || len(svcs) != 2 || svcs[1].Env["API_URL"] != "http://localhost:{port.api}" {
		t.Fatalf("services: %q %+v", app, svcs)
	}
	if svcs, _ := DefaultProject().AppServices(); len(svcs) != 0 {
		t.Fatalf("defaults run nothing: %+v", svcs)
	}
	if b, _ := MarshalProject(DefaultProject()); strings.Contains(string(b), "\nrun:") {
		t.Fatalf("an unset run block is omitted:\n%s", b)
	}
}

func TestRunValidation(t *testing.T) {
	for yaml, want := range map[string]string{
		"run: { services: [ { name: Web, command: x } ] }":                        "lowercase",
		"run: { services: [ { name: setup, command: x } ] }":                      "reserved",
		"run: { services: [ { name: a, command: x }, { name: a, command: y } ] }": "twice",
		"run: { services: [ { name: a, command: '' } ] }":                         "command is empty",
		"run: { app: b, services: [ { name: a, command: x } ] }":                  "not one of",
	} {
		_, err := ParseProject([]byte("version: 1\n" + yaml))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", yaml, err, want)
		}
	}
}
