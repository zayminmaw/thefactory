package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFindSource(t *testing.T) {
	id := int64(4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"root": "/mnt/source", "sources": []addSource{
			{Name: "app", Path: "/mnt/source/app", Rel: "app", Head: "abc"},
			{Name: "app", Path: "/mnt/source/org/app", Rel: "org/app", Head: "def", ProjectID: &id},
			{Name: "fresh", Path: "/mnt/source/fresh", Rel: "fresh", Empty: true},
			{Name: "tables", Path: "/mnt/source/tables", Rel: "tables"}, // HEAD unreadable on the server
		}})
	}))
	defer srv.Close()
	c := &apiClient{base: srv.URL}
	if s, err := c.findSource("/Users/me/code/app", "def"); err != nil || s.Path != "/mnt/source/org/app" || s.ProjectID == nil {
		t.Fatalf("by head: %+v %v", s, err)
	}
	if s, err := c.findSource("/Users/me/code/fresh", ""); err != nil || s.Path != "/mnt/source/fresh" {
		t.Fatalf("empty repo: %+v %v", s, err)
	}
	if _, err := c.findSource("/Users/me/code/app", "zzz"); err == nil || !strings.Contains(err.Error(), "different commit") {
		t.Fatalf("other copy: %v", err)
	}
	if _, err := c.findSource("/Users/me/code/tables", "abc"); err == nil || !strings.Contains(err.Error(), "can't read its HEAD") {
		t.Fatalf("unreadable head: %v", err)
	}
	if _, err := c.findSource("/Users/me/elsewhere/other", "abc"); err == nil || !strings.Contains(err.Error(), "--url") {
		t.Fatalf("not mounted: %v", err)
	}
}
