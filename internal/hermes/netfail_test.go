package hermes

import "testing"

func TestGitHubNetworkFailure(t *testing.T) {
	yes := []string{
		"✗ Could not resolve the stable source channel: No published stable release could be verified: Command '['git', '-c', 'windows.appendAtomically=false', 'ls-remote', '--tags', 'origin', 'refs/tags/v1.0.4', 'refs/tags/v1.0.4^{}']' timed out after 60 seconds. No update was applied.",
		"fatal: unable to access 'https://github.com/NousResearch/hermes-agent.git/': Failed to connect to github.com port 443 after 21040 ms: Could not connect to server",
		"fatal: unable to access 'https://github.com/x/y.git/': Could not resolve host: github.com",
		"Connection to api.github.com failed (timed out) — check your connection, firewall or proxy.",
		"git fetch origin timed out after 30 seconds",
	}
	no := []string{
		"GitHub API rate limit exceeded for 203.0.113.9.",
		"Traceback (most recent call last):\nValueError: bad",
		"→ Selected release available: stable v0.22.1 (abcdef012345)",
		"python resolve failed: HTTP Error 504",
		"pip install timed out after 60 seconds",
		"",
	}
	for _, s := range yes {
		if !GitHubNetworkFailure(s) {
			t.Errorf("not recognised as a GitHub network failure: %q", s)
		}
	}
	for _, s := range no {
		if GitHubNetworkFailure(s) {
			t.Errorf("wrongly recognised as a GitHub network failure: %q", s)
		}
	}
}
