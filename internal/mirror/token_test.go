package mirror

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/ghauth"
)

// The GitHub token on every API call. The
// fake GitHub below is an httptest server; no test reaches the real API, and
// the token is a made-up value.

const fakeTok = "github_pat_FAKE1111111111111111111111_testonlynotarealtoken1111111111111111"

const (
	headSHA = "1111111111111111111111111111111111111111"
	relTag  = "v1.0.7"
)

// rateLimitedGitHub: anonymous callers have used up their 60/h (403 with
// the rate-limit headers, as seen on a real PC); a caller with the
// right token gets the compare. It records every Authorization header.
type rateLimitedGitHub struct {
	mu    sync.Mutex
	auths []string
	paths []string
	good  string
}

func (g *rateLimitedGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a := r.Header.Get("Authorization")
	g.mu.Lock()
	g.auths = append(g.auths, a)
	g.paths = append(g.paths, r.URL.Path)
	g.mu.Unlock()
	switch {
	case a == "":
		w.Header().Set("X-RateLimit-Limit", "60")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Date(2026, 12, 18, 18, 35, 0, 0, time.UTC).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	case a != "Bearer "+g.good:
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	default:
		switch {
		case strings.Contains(r.URL.Path, "/compare/"):
			_, _ = w.Write([]byte(`{"status":"ahead","ahead_by":10751,"files":[{"filename":"pyproject.toml"}]}`))
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			_, _ = w.Write([]byte(`{"tag_name":"v1.0.7"}`))
		default:
			_, _ = w.Write([]byte(strings.Repeat("2", 40)))
		}
	}
}

type tokenWorld struct {
	gh   *rateLimitedGitHub
	svc  *Svc
	logs []string
	mu   sync.Mutex
	home string
}

func newTokenWorld(t *testing.T, tok ghauth.Token) *tokenWorld {
	t.Helper()
	w := &tokenWorld{gh: &rateLimitedGitHub{good: fakeTok}, home: t.TempDir()}
	srv := httptest.NewServer(w.gh)
	t.Cleanup(srv.Close)
	logf := func(s string) { w.mu.Lock(); w.logs = append(w.logs, s); w.mu.Unlock() }
	w.svc = New(Deps{Home: w.home, APIBase: srv.URL, Log: logf, Out: logf,
		Auth: ghauth.NewClient(tok, logf)})
	return w
}

func (w *tokenWorld) allOutput(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(w.home, "logs", logFile))
	return strings.Join(w.logs, "\n") + "\n" + string(b)
}

func resolveEnv(t *testing.T, name string) ghauth.Token {
	t.Helper()
	tok, _ := ghauth.Resolve(ghauth.Options{Getenv: func(k string) string {
		if k == name {
			return fakeTok
		}
		return ""
	}})
	return tok
}

// GITHUB_TOKEN was set, the anonymous limit was used up,
// and the release compare still failed, with no status in the log. With the
// token applied the compare goes through.
func TestCompareUsesTokenWhenAnonymousLimitIsUsedUp(t *testing.T) {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		w := newTokenWorld(t, resolveEnv(t, name))
		cmp := w.svc.APICompareTo(context.Background(), headSHA, relTag)
		if cmp == nil || cmp.Commits != 10751 || cmp.Status != "ahead" {
			t.Fatalf("%s: compare failed: %+v\n%s", name, cmp, w.allOutput(t))
		}
		if len(w.gh.auths) != 1 || w.gh.auths[0] != "Bearer "+fakeTok {
			t.Errorf("%s: compare went out without the token", name)
		}
	}
}

func TestEveryAPICallSendsTheToken(t *testing.T) {
	w := newTokenWorld(t, resolveEnv(t, "GITHUB_TOKEN"))
	ctx := context.Background()
	if _, ok := w.svc.APIMainSHA(ctx); !ok {
		t.Error("main sha failed")
	}
	_ = w.svc.APICompare(ctx, headSHA)
	_ = w.svc.APICompareTo(ctx, headSHA, relTag)
	_, _ = w.svc.apiGet(ctx, "/repos/"+Repo+"/releases/latest", "application/vnd.github+json", time.Second, 1<<20)
	_, _ = w.svc.apiGet(ctx, "/repos/"+Repo, "application/vnd.github+json", time.Second, 1<<20)
	if len(w.gh.auths) != 5 {
		t.Fatalf("calls %d, want 5", len(w.gh.auths))
	}
	for i, a := range w.gh.auths {
		if a != "Bearer "+fakeTok {
			t.Errorf("call %d (%s) without the token", i, w.gh.paths[i])
		}
	}
}

func TestFailedCallLogsStatusAndResetNeverTheToken(t *testing.T) {
	w := newTokenWorld(t, ghauth.Token{}) // anonymous: rate limited
	if cmp := w.svc.APICompareTo(context.Background(), headSHA, relTag); cmp != nil {
		t.Fatalf("anonymous compare answered: %+v", cmp)
	}
	out := w.allOutput(t)
	for _, want := range []string{"GitHub API /repos/" + Repo + "/compare/" + headSHA + "..." + relTag + " failed: HTTP 403 (rate limit 60/h, resets ", "(token: none)"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

func TestRejectedTokenWarnsOnceAndFallsBackToAnonymous(t *testing.T) {
	w := newTokenWorld(t, resolveEnv(t, "GITHUB_TOKEN"))
	w.gh.good = "some-other-token" // GitHub rejects ours: 401
	ctx := context.Background()
	_ = w.svc.APICompareTo(ctx, headSHA, relTag)
	_, _ = w.svc.APIMainSHA(ctx)
	out := w.allOutput(t)
	if n := strings.Count(out, "GitHub rejected the token from env GITHUB_TOKEN (HTTP 401"); n != 1 {
		t.Errorf("rejection warned %d times, want 1:\n%s", n, out)
	}
	// call 1 with the token (401), its anonymous retry, call 2 anonymous only
	if strings.Join(w.gh.auths, "|") != "Bearer "+fakeTok+"||" {
		t.Errorf("auth sequence wrong (%d requests)", len(w.gh.auths))
	}
	if !strings.Contains(out, "HTTP 403 (rate limit") {
		t.Errorf("anonymous fallback's status not logged:\n%s", out)
	}
}

// Every line this package produced in these scenarios, the mirror log file
// included, is free of the token.
func TestTokenNeverInMirrorOutput(t *testing.T) {
	for _, good := range []string{fakeTok, "other"} {
		w := newTokenWorld(t, resolveEnv(t, "GITHUB_TOKEN"))
		w.gh.good = good
		ctx := context.Background()
		_ = w.svc.APICompareTo(ctx, headSHA, relTag)
		_, _ = w.svc.APIMainSHA(ctx)
		_ = w.svc.CronRefresh(ctx)
		out := w.allOutput(t) + "\n" + strings.Join([]string{w.svc.d.Auth.String(), w.svc.d.Auth.Source()}, "\n")
		if strings.Contains(out, fakeTok) || strings.Contains(out, "FAKE1111") {
			t.Fatalf("token leaked into output")
		}
	}
}
