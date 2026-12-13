package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// `factory add [dir]` runs on the host, like `code .`: it finds the repo in the
// factory's mounted source folder and creates a project for it through the API.
// The server sees the repo under its own path (/mnt/source/...), so the repo is
// matched by folder name and HEAD commit rather than by host path.

type addSource struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Rel       string `json:"rel"`
	Head      string `json:"head"`
	Empty     bool   `json:"empty"`
	ProjectID *int64 `json:"project_id"`
}

func runAdd(args []string) error {
	fs := flag.NewFlagSet("add", flag.ExitOnError)
	server := fs.String("server", env("FACTORY_URL", "http://127.0.0.1:7777"), "board URL")
	name := fs.String("name", "", "project name (default: the folder name)")
	useURL := fs.Bool("url", false, "clone from the repo's origin remote instead of the mounted folder")
	noOpen := fs.Bool("no-open", false, "do not open the board in the browser")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: factory add [flags] [dir]\n\nAdds the git repo in dir (default .) to the factory and opens its board.")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	dir := cmp.Or(fs.Arg(0), ".")
	c := &apiClient{base: strings.TrimRight(*server, "/"), password: os.Getenv("FACTORY_PASSWORD")}

	top, err := gitOut(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("%s is not inside a git repository", dir)
	}
	head, _ := gitOut(top, "rev-parse", "--verify", "-q", "HEAD") // empty for a repo with no commits

	body := map[string]any{"name": *name}
	if *useURL {
		origin, err := gitOut(top, "remote", "get-url", "origin")
		if err != nil || origin == "" {
			return errors.New("the repo has no origin remote to clone from")
		}
		body["repo_url"] = origin
	} else {
		src, err := c.findSource(top, head)
		if err != nil {
			return err
		}
		if src.ProjectID != nil {
			url := fmt.Sprintf("%s/p/%d", c.base, *src.ProjectID)
			fmt.Printf("%s is already a project: %s\n", filepath.Base(top), url)
			openBrowser(url, *noOpen)
			return nil
		}
		body["source_path"] = src.Path
	}

	var p struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := c.do("POST", "/api/projects", body, &p); err != nil {
		return err
	}
	url := fmt.Sprintf("%s/p/%d", c.base, p.ID)
	fmt.Printf("Added %s. The factory is cloning it now: %s\n", p.Name, url)
	openBrowser(url, *noOpen)
	return nil
}

// findSource picks the mounted repo that is this one: same folder name, and
// the same HEAD commit (both empty for a repo with no commits yet).
func (c *apiClient) findSource(top, head string) (*addSource, error) {
	var list struct {
		Root    string      `json:"root"`
		Sources []addSource `json:"sources"`
	}
	if err := c.do("GET", "/api/sources", nil, &list); err != nil {
		return nil, err
	}
	base := filepath.Base(top)
	var named []addSource
	for _, s := range list.Sources {
		if filepath.Base(s.Path) == base {
			named = append(named, s)
		}
	}
	for _, s := range named {
		if s.Head == head {
			return &s, nil
		}
	}
	if head != "" {
		for _, s := range named {
			if s.Head == "" && !s.Empty { // the server couldn't read its HEAD (reftable, unreadable refs)
				return nil, fmt.Errorf("found %s in the factory's folder, but the factory can't read its HEAD commit, so it can't confirm it is %s; pass --url to clone from origin instead", s.Rel, top)
			}
		}
	}
	if len(named) > 0 {
		return nil, fmt.Errorf("found %s in the factory's folder, but it is at a different commit than %s, so it may be another copy; commit or check out the same branch in both, or pass --url", named[0].Rel, top)
	}
	return nil, fmt.Errorf(`%s is not in the folder the factory can see (%s in the container).
Move or clone it into your FACTORY_SOURCE folder (./sources by default) and try again,
or run "factory add --url" to clone it from its origin remote instead`, top, list.Root)
}

type apiClient struct {
	base, password string
}

func (c *apiClient) do(method, path string, in, out any) error {
	var rd io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.password != "" {
		req.SetBasicAuth("factory", c.password)
	}
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the factory at %s: is it running? (docker compose up -d)", c.base)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			if res.StatusCode == http.StatusUnauthorized {
				return errors.New("the board needs its password: set FACTORY_PASSWORD")
			}
			return errors.New(e.Error)
		}
		return fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

func openBrowser(url string, skip bool) {
	if skip {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	default:
		return
	}
	_ = cmd.Start()
}
