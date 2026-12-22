// Package ghauth finds an optional GitHub token for Safe Update's GitHub API
// calls and applies it to requests. A token is never required: without one
// the calls go out anonymously, as before. The token value never leaves this
// package except as the Authorization header of a request to the GitHub API:
// Token's String, GoString and Format print only where it came from.
package ghauth

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// maxTokenFile is the largest token file read (a GitHub token is < 300 bytes).
const maxTokenFile = 4096

// Token is a resolved token and where it came from. The zero value is "none".
type Token struct {
	value  string
	source string
}

// Source is what the log may say about the token: "env GITHUB_TOKEN",
// "env GH_TOKEN", "file <path>" or "none".
func (t Token) Source() string {
	if t.value == "" {
		return "none"
	}
	return t.source
}

// Set reports whether a token was found.
func (t Token) Set() bool { return t.value != "" }

// String, GoString and Format keep the value out of every print path
// (%v, %+v, %#v, %s, %q, errors, panics).
func (t Token) String() string   { return "token(" + t.Source() + ")" }
func (t Token) GoString() string { return t.String() }
func (t Token) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, t.String())
}

// Options are the inputs of Resolve.
type Options struct {
	Getenv func(string) string
	// File is github.token_file from safe-update.yaml, already expanded
	// ("" = none).
	File string
	// OthersCanRead reports whether users other than the current one can
	// read path; known=false when that cannot be determined. nil = the
	// platform check (see othersCanRead).
	OthersCanRead func(path string) (others, known bool)
}

// Resolve picks the token: GITHUB_TOKEN, then GH_TOKEN, then the token
// file. notes are one-line warnings for the log (never containing the
// token). A token file that is missing, empty, unreadable or not a token is
// ignored with a note; nothing here is ever fatal.
func Resolve(o Options) (tok Token, notes []string) {
	getenv := o.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			if !plausible(v) {
				notes = append(notes, "token: env "+name+" is set but does not look like a token (spaces, line breaks or control characters); ignored")
				continue
			}
			return Token{value: v, source: "env " + name}, notes
		}
	}
	if o.File == "" {
		return Token{}, notes
	}
	path := o.File
	f, err := os.Open(path)
	if err != nil {
		notes = append(notes, fmt.Sprintf("token: file %s could not be opened (%s); continuing without a token", path, errClass(err)))
		return Token{}, notes
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	_ = f.Close()
	switch {
	case err != nil:
		notes = append(notes, fmt.Sprintf("token: file %s could not be read (%s); continuing without a token", path, errClass(err)))
		return Token{}, notes
	case len(b) > maxTokenFile:
		notes = append(notes, fmt.Sprintf("token: file %s is larger than %d bytes, so it is not a token; ignored", path, maxTokenFile))
		return Token{}, notes
	}
	v := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if v == "" {
		notes = append(notes, "token: file "+path+" is empty; ignored")
		return Token{}, notes
	}
	if !plausible(v) {
		notes = append(notes, "token: file "+path+" does not hold a single token (spaces, line breaks or control characters inside); ignored")
		return Token{}, notes
	}
	check := o.OthersCanRead
	if check == nil {
		check = othersCanRead
	}
	if others, known := check(path); known && others {
		notes = append(notes, "token: file "+path+" can be read by other users of this computer; restrict it to your own account")
	}
	return Token{value: v, source: "file " + path}, notes
}

// plausible: one word of printable characters (a token never has spaces).
func plausible(v string) bool {
	for _, r := range v {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// errClass names an OS error without its text (which is fine to log, but
// short is better on a card).
func errClass(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "not found"
	case errors.Is(err, os.ErrPermission):
		return "access denied"
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return "error"
}

// ExpandFile makes a configured token-file path absolute: a relative path is
// taken relative to dir (the folder of safe-update.yaml).
func ExpandFile(p, dir string) string {
	if p == "" || filepath.IsAbs(p) || dir == "" {
		return p
	}
	return filepath.Join(dir, p)
}

// Client applies a token to GitHub API requests and drops it for the rest
// of the run once GitHub rejects it (HTTP 401).
type Client struct {
	tok  Token
	warn func(string)

	mu       sync.Mutex
	rejected bool
}

// NewClient wraps tok. warn receives the one-line warning about a rejected
// token (may be nil).
func NewClient(tok Token, warn func(string)) *Client {
	return &Client{tok: tok, warn: warn}
}

// Source is the token's source for the log ("none" for a nil client).
func (c *Client) Source() string {
	if c == nil {
		return "none"
	}
	return c.tok.Source()
}

// String and Format keep the token out of prints of the client itself.
func (c *Client) String() string { return "ghauth.Client(" + c.Source() + ")" }
func (c *Client) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, c.String())
}

func (c *Client) active() bool {
	if c == nil || !c.tok.Set() {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.rejected
}

// FromFile reports whether the token came from github.token_file.
func (c *Client) FromFile() bool {
	return c != nil && c.tok.Set() && strings.HasPrefix(c.tok.source, "file ")
}

// HermesEnv is what Safe Update adds to the environment of Hermes' own
// `hermes update --check` (and nothing else: the file token never goes to
// `hermes update` or a gateway), so that Hermes' release check
// uses the token too. Only a token from
// github.token_file is passed on: a token from GITHUB_TOKEN or GH_TOKEN
// already reaches Hermes through the inherited environment. A token GitHub
// rejected in this run is not passed on. nil = add nothing. The map is
// for execx.Cmd.Env only: never log or print it.
func (c *Client) HermesEnv() map[string]string {
	if !c.FromFile() || !c.active() {
		return nil
	}
	return map[string]string{"GITHUB_TOKEN": c.tok.value}
}

// Do sends req with the token when one is active. A 401 to a request that
// carried the token marks it rejected, warns once, and sends the request
// again without it. req must be bodiless (GET).
func (c *Client) Do(hc *http.Client, req *http.Request) (*http.Response, error) {
	if !c.active() {
		return hc.Do(req)
	}
	authed := req.Clone(req.Context())
	authed.Header.Set("Authorization", "Bearer "+c.tok.value)
	resp, err := hc.Do(authed)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	c.mu.Lock()
	first := !c.rejected
	c.rejected = true
	c.mu.Unlock()
	if first && c.warn != nil {
		c.warn("GitHub rejected the token from " + c.tok.Source() + " (HTTP 401: expired, revoked or mistyped); continuing without a token for the rest of this run")
	}
	anon := req.Clone(req.Context())
	anon.Header.Del("Authorization")
	return hc.Do(anon)
}

// FailureText describes a non-200 answer for the log: the status, and for
// an exhausted rate limit when it resets. It never includes the body.
func FailureText(resp *http.Response) string {
	if resp == nil {
		return "no response"
	}
	s := "HTTP " + strconv.Itoa(resp.StatusCode)
	h := resp.Header
	limited := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (h.Get("X-RateLimit-Remaining") == "0" || h.Get("Retry-After") != ""))
	if !limited {
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return s + " (unauthorized)"
		case http.StatusForbidden:
			return s + " (forbidden)"
		case http.StatusNotFound:
			return s + " (not found)"
		}
		return s
	}
	s += " (rate limit"
	if lim := h.Get("X-RateLimit-Limit"); lim != "" {
		s += " " + lim + "/h"
	}
	if r, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && r > 0 {
		s += ", resets " + time.Unix(r, 0).Format("2006-01-02 15:04:05 -07:00")
	} else if ra := h.Get("Retry-After"); ra != "" {
		s += ", retry after " + ra + " s"
	}
	return s + ")"
}
