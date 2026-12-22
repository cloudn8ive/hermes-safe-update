package ghauth

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTok is a made-up value in the shape of a fine-grained token. No real
// token is ever used by these tests.
const fakeTok = "github_pat_FAKE0000000000000000000000_testonlynotarealtoken0000000000000000"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func noOthers(string) (bool, bool) { return false, true }

func TestResolveOrder(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "token.txt")
	if err := os.WriteFile(file, []byte("  "+fakeTok+"-file\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		env  map[string]string
		file string
		want string
	}{
		{"GITHUB_TOKEN first", map[string]string{"GITHUB_TOKEN": fakeTok + "-a", "GH_TOKEN": fakeTok + "-b"}, file, "env GITHUB_TOKEN"},
		{"GH_TOKEN second", map[string]string{"GH_TOKEN": fakeTok + "-b"}, file, "env GH_TOKEN"},
		{"file third", nil, file, "file " + file},
		{"none", nil, "", "none"},
		{"blank env skipped", map[string]string{"GITHUB_TOKEN": "   "}, file, "file " + file},
	}
	for _, c := range cases {
		tok, _ := Resolve(Options{Getenv: env(c.env), File: c.file, OthersCanRead: noOthers})
		if tok.Source() != c.want {
			t.Errorf("%s: source %q, want %q", c.name, tok.Source(), c.want)
		}
	}
	tok, _ := Resolve(Options{Getenv: env(nil), File: file, OthersCanRead: noOthers})
	if tok.value != fakeTok+"-file" {
		t.Errorf("file token not trimmed")
	}
}

func TestResolveFileProblemsAreIgnoredWithANote(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := map[string]struct {
		path string
		note string
	}{
		"empty":    {write("empty.txt", " \r\n\t"), "is empty; ignored"},
		"missing":  {filepath.Join(dir, "nope.txt"), "could not be opened (not found)"},
		"two":      {write("two.txt", fakeTok+"\n"+fakeTok), "does not hold a single token"},
		"too big":  {write("big.txt", strings.Repeat("a", maxTokenFile+1)), "larger than"},
		"a folder": {dir, "could not be read"},
	}
	for name, c := range cases {
		tok, notes := Resolve(Options{Getenv: env(nil), File: c.path, OthersCanRead: noOthers})
		if tok.Set() || tok.Source() != "none" {
			t.Errorf("%s: token set from a bad file", name)
		}
		if len(notes) != 1 || !strings.Contains(notes[0], c.note) {
			t.Errorf("%s: notes %q, want %q", name, notes, c.note)
		}
	}
}

func TestResolveWarnsWhenOthersCanRead(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.txt")
	if err := os.WriteFile(p, []byte(fakeTok), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		others, known, warn bool
	}{{true, true, true}, {false, true, false}, {true, false, false}} {
		tok, notes := Resolve(Options{Getenv: env(nil), File: p, OthersCanRead: func(string) (bool, bool) { return c.others, c.known }})
		if !tok.Set() {
			t.Fatalf("token not used (a permission warning must never block it)")
		}
		got := len(notes) == 1 && strings.Contains(notes[0], "can be read by other users")
		if got != c.warn || (!c.warn && len(notes) != 0) {
			t.Errorf("others=%v known=%v: notes %q", c.others, c.known, notes)
		}
	}
	// the real platform check runs without failing on a temp file
	_, _ = othersCanRead(p)
}

func TestTokenNeverPrints(t *testing.T) {
	tok := Token{value: fakeTok, source: "env GITHUB_TOKEN"}
	c := NewClient(tok, nil)
	type holder struct {
		T Token
		C *Client
	}
	h := holder{tok, c}
	var out []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		out = append(out, fmt.Sprintf(verb, tok), fmt.Sprintf(verb, c), fmt.Sprintf(verb, h), fmt.Sprintf(verb, &h))
	}
	out = append(out, fmt.Errorf("wrapped: %v", tok).Error(), tok.String(), c.String())
	func() {
		defer func() { out = append(out, fmt.Sprint(recover())) }()
		panic(tok)
	}()
	for _, s := range out {
		if strings.Contains(s, fakeTok) || strings.Contains(s, "FAKE0000") {
			t.Fatalf("token printed: %q", s)
		}
	}
}

// fakeGitHub answers like api.github.com: 401 for a token it does not
// accept, and records the Authorization header of every request.
type fakeGitHub struct {
	mu     sync.Mutex
	auths  []string
	accept string // the token it accepts ("" = rejects every token)
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a := r.Header.Get("Authorization")
	f.mu.Lock()
	f.auths = append(f.auths, a)
	f.mu.Unlock()
	if a != "" && a != "Bearer "+f.accept {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	_, _ = w.Write([]byte("ok"))
}

func get(t *testing.T, c *Client, url string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	resp, err := c.Do(http.DefaultClient, req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestClientSendsTokenWhenAccepted(t *testing.T) {
	f := &fakeGitHub{accept: fakeTok}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := NewClient(Token{value: fakeTok, source: "env GH_TOKEN"}, func(string) { t.Error("no warning expected") })
	for i := 0; i < 2; i++ {
		if code := get(t, c, srv.URL+"/repos/x/y"); code != 200 {
			t.Fatalf("status %d", code)
		}
	}
	if len(f.auths) != 2 || f.auths[0] != "Bearer "+fakeTok || f.auths[1] != "Bearer "+fakeTok {
		t.Errorf("auth headers %d", len(f.auths))
	}
	// no token: anonymous, no header
	f.auths = nil
	if code := get(t, NewClient(Token{}, nil), srv.URL+"/x"); code != 200 || f.auths[0] != "" {
		t.Errorf("anonymous call sent a header or failed: %d", code)
	}
	var nilClient *Client
	if code := get(t, nilClient, srv.URL+"/x"); code != 200 {
		t.Errorf("nil client: %d", code)
	}
}

func TestClientRejectedTokenFallsBackToAnonymousOnce(t *testing.T) {
	f := &fakeGitHub{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	var warns []string
	c := NewClient(Token{value: fakeTok, source: "file X:\\t.txt"}, func(s string) { warns = append(warns, s) })
	for i := 0; i < 3; i++ {
		if code := get(t, c, srv.URL+"/repos/x/y"); code != 200 {
			t.Fatalf("call %d: status %d", i, code)
		}
	}
	// first call: with token (401) then anonymous; later calls anonymous only
	want := []string{"Bearer " + fakeTok, "", "", ""}
	if strings.Join(f.auths, "|") != strings.Join(want, "|") {
		t.Errorf("auth sequence wrong (%d requests)", len(f.auths))
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "HTTP 401") || !strings.Contains(warns[0], "file X:\\t.txt") || strings.Contains(warns[0], fakeTok) {
		t.Errorf("warnings %q", warns)
	}
}

func TestFailureText(t *testing.T) {
	reset := time.Date(2026, 12, 18, 18, 12, 0, 0, time.Local)
	h := http.Header{}
	h.Set("X-RateLimit-Remaining", "0")
	h.Set("X-RateLimit-Limit", "60")
	h.Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
	got := FailureText(&http.Response{StatusCode: 403, Header: h})
	if !strings.Contains(got, "HTTP 403 (rate limit 60/h, resets 2026-12-18 18:12:00") {
		t.Errorf("rate limit: %q", got)
	}
	for code, want := range map[int]string{401: "HTTP 401 (unauthorized)", 403: "HTTP 403 (forbidden)", 404: "HTTP 404 (not found)", 502: "HTTP 502"} {
		if got := FailureText(&http.Response{StatusCode: code, Header: http.Header{}}); got != want {
			t.Errorf("%d: %q", code, got)
		}
	}
	h2 := http.Header{}
	h2.Set("Retry-After", "60")
	if got := FailureText(&http.Response{StatusCode: 429, Header: h2}); got != "HTTP 429 (rate limit, retry after 60 s)" {
		t.Errorf("429: %q", got)
	}
}

func TestExpandFile(t *testing.T) {
	abs, _ := filepath.Abs(filepath.Join("x", "t.txt"))
	if ExpandFile(abs, "D") != abs || ExpandFile("", "D") != "" {
		t.Error("absolute or empty path changed")
	}
	if got := ExpandFile("t.txt", filepath.Join("a", "b")); got != filepath.Join("a", "b", "t.txt") {
		t.Errorf("relative: %q", got)
	}
	if !errors.Is(os.ErrNotExist, os.ErrNotExist) { // keep errors imported for the class helper
		t.Fatal()
	}
}
