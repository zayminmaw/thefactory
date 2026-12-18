package gitd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Serve accepts requests on a Unix socket. The socket file is created with
// mode 0660 so only its owner and group (the server's user) can connect.
func Serve(ctx context.Context, svc *Service, sock string) error {
	os.MkdirAll(filepath.Dir(sock), 0o755)
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(sock, 0o660); err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() {
			defer conn.Close()
			var req Request
			if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&req); err != nil {
				json.NewEncoder(conn).Encode(Response{Error: "bad request"})
				return
			}
			c, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			resp := svc.Handle(c, req)
			req.Token = "" // never logged
			slog.Info("gitd", "op", req.Op, "project", req.Project, "branch", req.Branch, "ok", resp.OK, "error", resp.Error)
			json.NewEncoder(conn).Encode(resp)
		}()
	}
}

// Client talks to gitd over its socket.
type Client struct {
	Socket    string
	MirrorDir string
}

func (c *Client) MirrorPath(project string) string { return filepath.Join(c.MirrorDir, project+".git") }

func (c *Client) call(ctx context.Context, req Request) (Response, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, err
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Response{}, err
	}
	if !resp.OK {
		if resp.Permanent {
			return resp, PermanentError{resp.Error}
		}
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

func (c *Client) Sync(ctx context.Context, project, upstream string) error {
	_, err := c.call(ctx, Request{Op: "sync", Project: project, Upstream: upstream})
	return err
}

func (c *Client) Remove(ctx context.Context, project string) error {
	_, err := c.call(ctx, Request{Op: "remove", Project: project})
	return err
}

func (c *Client) Push(ctx context.Context, project, upstream, workRepo, branch string) (string, error) {
	r, err := c.call(ctx, Request{Op: "push", Project: project, Upstream: upstream, WorkRepo: workRepo, Branch: branch})
	return r.SHA, err
}

// val unwraps a response payload; a missing one is the zero value.
func val[T any](p *T, err error) (T, error) {
	var zero T
	if p == nil {
		return zero, err
	}
	return *p, err
}

func (c *Client) TokenStatus(ctx context.Context) (TokenStatus, error) {
	r, err := c.call(ctx, Request{Op: "token_status"})
	return val(r.Token, err)
}

func (c *Client) SetToken(ctx context.Context, token string) (TokenStatus, error) {
	r, err := c.call(ctx, Request{Op: "token_set", Token: token})
	return val(r.Token, err)
}

func (c *Client) ClearToken(ctx context.Context) error {
	_, err := c.call(ctx, Request{Op: "token_clear"})
	return err
}

func (c *Client) pr(ctx context.Context, req Request) (PR, error) {
	r, err := c.call(ctx, req)
	return val(r.PR, err)
}

func (c *Client) OpenPR(ctx context.Context, upstream, branch, base, title, body string) (PR, error) {
	return c.pr(ctx, Request{Op: "pr_open", Upstream: upstream, Branch: branch, Base: base, Title: title, Body: body})
}

func (c *Client) GetPR(ctx context.Context, upstream string, number int, withChecks bool) (PR, error) {
	return c.pr(ctx, Request{Op: "pr_get", Upstream: upstream, Number: number, Checks: withChecks})
}

func (c *Client) MergePR(ctx context.Context, upstream string, number int, sha, method, title string) (PR, error) {
	return c.pr(ctx, Request{Op: "pr_merge", Upstream: upstream, Number: number, SHA: sha, Method: method, Title: title})
}

func (c *Client) MergedPRs(ctx context.Context, upstream string, numbers []int) ([]int, error) {
	r, err := c.call(ctx, Request{Op: "prs_merged", Upstream: upstream, Numbers: numbers})
	return r.Merged, err
}

func (c *Client) CheckRemote(ctx context.Context, upstream string) (RemoteCheck, error) {
	r, err := c.call(ctx, Request{Op: "check_remote", Upstream: upstream})
	return val(r.Remote, err)
}

func (c *Client) PRFeedback(ctx context.Context, upstream string, number int, since string) ([]FeedbackItem, error) {
	r, err := c.call(ctx, Request{Op: "pr_feedback", Upstream: upstream, Number: number, Since: since})
	return r.Feedback, err
}
