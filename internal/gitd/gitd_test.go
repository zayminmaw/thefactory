package gitd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"thefactory/internal/gitx"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitx.Plain{Env: []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}}.Git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSyncAndPushViaSocket(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	// The user's local repo, with main checked out.
	src := filepath.Join(root, "src")
	os.MkdirAll(src, 0o755)
	run(t, src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644)
	run(t, src, "add", ".")
	run(t, src, "commit", "-q", "-m", "init")

	svc := &Service{Dir: filepath.Join(root, "gitd")}
	sock := filepath.Join(os.TempDir(), "gitd-test.sock")
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go Serve(sctx, svc, sock)
	time.Sleep(100 * time.Millisecond)
	cl := &Client{Socket: sock, MirrorDir: svc.Dir}

	if err := cl.Sync(ctx, "demo", src); err != nil {
		t.Fatal(err)
	}
	// The factory's working clone uses the mirror as origin.
	work := filepath.Join(root, "work")
	run(t, root, "clone", "-q", cl.MirrorPath("demo"), work)
	run(t, work, "checkout", "-q", "-b", "factory/FAC-1")
	os.WriteFile(filepath.Join(work, "b.txt"), []byte("b"), 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "-q", "-m", "card")
	want := run(t, work, "rev-parse", "HEAD")

	sha, err := cl.Push(ctx, "demo", src, work, "factory/FAC-1")
	if err != nil {
		t.Fatal(err)
	}
	if sha != want || run(t, src, "rev-parse", "factory/FAC-1") != want {
		t.Fatalf("pushed %s, want %s", sha, want)
	}
	if _, err := cl.Push(ctx, "demo", src, work, "main"); err == nil {
		t.Fatal("pushing main must be refused")
	}
	// An error retrying cannot fix stays permanent across the socket.
	if _, err := cl.GetPR(ctx, src, 1, true); err == nil || !IsPermanent(err) {
		t.Fatalf("PR of a local path: %v (permanent %v)", err, IsPermanent(err))
	}
	// A hook planted in the working clone must not run during push.
	os.WriteFile(filepath.Join(work, ".git", "hooks", "pre-push"), []byte("#!/bin/sh\ntouch "+filepath.Join(root, "pwned")+"\n"), 0o755)
	os.WriteFile(filepath.Join(work, "c.txt"), []byte("c"), 0o644)
	run(t, work, "add", ".")
	run(t, work, "commit", "-q", "-m", "more")
	if _, err := cl.Push(ctx, "demo", src, work, "factory/FAC-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "pwned")); err == nil {
		t.Fatal("hook from the working clone ran")
	}
}

// Remove deletes only the named project's mirror, tolerates a missing one,
// and refuses names that could reach outside the mirror folder.
func TestRemoveMirror(t *testing.T) {
	s := &Service{Dir: t.TempDir()}
	for _, n := range []string{"demo", "other"} {
		os.MkdirAll(filepath.Join(s.MirrorPath(n), "refs"), 0o755)
	}
	ctx := context.Background()
	if r := s.Handle(ctx, Request{Op: "remove", Project: "demo"}); !r.OK {
		t.Fatalf("remove: %+v", r)
	}
	if _, err := os.Stat(s.MirrorPath("demo")); !os.IsNotExist(err) {
		t.Fatal("mirror still there")
	}
	if _, err := os.Stat(s.MirrorPath("other")); err != nil {
		t.Fatal("another project's mirror was removed")
	}
	if err := s.Remove(ctx, "demo"); err != nil {
		t.Fatalf("missing mirror: %v", err)
	}
	for _, bad := range []string{"../x", "", ".hidden"} {
		if err := s.Remove(ctx, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
