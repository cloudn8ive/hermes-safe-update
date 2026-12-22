package update

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/statedb"
)

// Hermes' own fts_optimize_available(), asked on a throwaway copy of the
// verified copy (Safe Update v0.10.0), is the first source; the mirrored probe
// is the fallback; unknown is asked as before.

var (
	ownNoWork = statedb.HermesCheck{Answered: true, Work: false, Hermes: "0.24.0", API: "persistence_assembly.open_store_admin"}
	ownWork   = statedb.HermesCheck{Answered: true, Work: true, Hermes: "0.24.0", API: "persistence_assembly.open_store_admin"}
)

const v0240 = "Hermes Agent v0.24.0 (2027.1.1)\nInstall directory: X\nInstall method: git\n"

func TestHermesOwnNoWorkIsTrustedForAnyVersionAndSkipsTheQuestion(t *testing.T) {
	h, sd := sdHarness(t, v0240) // a version the mirrored probe does not know
	var logs bytes.Buffer
	h.logSink, h.logLevel = &logs, slog.LevelInfo
	sd.own = map[string]statedb.HermesCheck{"default": ownNoWork, "work": ownNoWork}
	sd.work = map[string]statedb.Compaction{"default": compactNoWork, "work": compactNoWork} // not trusted for 0.24
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if strings.Contains(h.output(), "Compact the session database") || len(h.optimizeCalls()) != 0 {
		t.Errorf("no question and no compaction expected\n%s", h.output())
	}
	h.mustContain("search index already compact for work, default (compaction would free nothing; " + storedDataNote + ")")
	if got := strings.Join(sd.backedUp(), " "); got != "work default" {
		t.Errorf("backups = %q: the copy is still made once each", got)
	}
	for _, want := range []string{`source=hermes-own`, `verdict="no work"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logs.String())
		}
	}
}

func TestHermesOwnWorkAsksTheQuestionWithoutCouldNotTell(t *testing.T) {
	h, sd := sdHarness(t, v0240)
	h.compactOK(sd)
	sd.own = map[string]statedb.HermesCheck{"default": ownWork, "work": ownWork}
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	h.mustContain("Compact the session database(s) before updating?")
	if strings.Contains(h.output(), "Could not tell") {
		t.Errorf("Hermes answered, so nothing is 'could not tell'\n%s", h.output())
	}
	if len(h.optimizeCalls()) != 2 {
		t.Errorf("optimize = %s", joined(h.optimizeCalls()))
	}
	// After the Y the compaction copies are the run's copies, once each.
	if got := strings.Join(sd.earlyBackedUp(), " "); got != "work default" {
		t.Errorf("early copies (before the question) = %q", got)
	}
	if got := strings.Join(sd.backedUp(), " "); got != "default work" {
		t.Errorf("backups after the close = %q", got)
	}
	if n := strings.Count(h.output(), "Safe Update kept its own verified copy: "); n != 1 {
		t.Errorf("the copies row appears %d times\n%s", n, h.output())
	}
}

func TestHermesOwnOnlyTheDatabaseWithWorkIsOffered(t *testing.T) {
	h, sd := sdHarness(t, v0240)
	h.compactOK(sd)
	sd.own = map[string]statedb.HermesCheck{"default": ownWork, "work": ownNoWork}
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if got := joined(h.optimizeCalls()); got != "sessions optimize-storage --yes" {
		t.Errorf("optimize calls = %q: only default has work", got)
	}
	h.mustContain("work: search index already compact, left alone")
}

func TestHermesOwnRequestIsTheVerifiedCopyNeverTheLiveDatabase(t *testing.T) {
	h, sd := sdHarness(t, v0240)
	sd.own = map[string]statedb.HermesCheck{"default": ownNoWork, "work": ownNoWork}
	h.managedPython = func() string { return `C:\py\python.exe` }
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if len(sd.ownReqs) != 2 {
		t.Fatalf("requests = %d", len(sd.ownReqs))
	}
	for _, r := range sd.ownReqs {
		for _, d := range sd.dbs {
			if r.Source == d.Path {
				t.Errorf("the check was pointed at the live database %s", d.Path)
			}
		}
		if !strings.Contains(r.Source, `safe-update-statedb`) {
			t.Errorf("Source = %q, want the verified copy under backups\\safe-update-statedb", r.Source)
		}
		if r.Python != `C:\py\python.exe` || r.Checkout != tHome+`\hermes-agent` || r.Home != tHome {
			t.Errorf("request = %+v", r)
		}
		if !strings.HasPrefix(r.ScratchRoot, tHome) || !strings.HasSuffix(r.ScratchRoot, `scratch`) {
			t.Errorf("ScratchRoot = %q", r.ScratchRoot)
		}
		if r.MinFree == 0 || r.Free == nil || r.KillTree == nil {
			t.Errorf("request lacks the disk floor, free function or tree kill: %+v", r)
		}
	}
}

func TestHermesOwnNoAnswerFallsBackToTheMirroredProbe(t *testing.T) {
	// a version the mirrored probe is read from: its "no work" is used
	h, sd := sdHarness(t, v0231)
	var logs bytes.Buffer
	h.logSink, h.logLevel = &logs, slog.LevelInfo
	sd.work = map[string]statedb.Compaction{"default": compactNoWork, "work": compactNoWork}
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if strings.Contains(h.output(), "Compact the session database") {
		t.Errorf("the mirrored probe said no work; no question expected\n%s", h.output())
	}
	for _, want := range []string{`source="mirrored probe"`, "the mirrored probe is used", "not scripted"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logs.String())
		}
	}
}

func TestHermesOwnNoAnswerAndUnknownAsksAsBefore(t *testing.T) {
	h, sd := sdHarness(t, v0240)
	h.compactOK(sd)
	var logs bytes.Buffer
	h.logSink, h.logLevel = &logs, slog.LevelInfo
	sd.work = map[string]statedb.Compaction{"default": compactNoWork, "work": compactNoWork} // untrusted for 0.24
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	h.mustContain("Compact the session database", "Could not tell whether compaction helps")
	if !strings.Contains(logs.String(), "source=unknown") {
		t.Errorf("log lacks source=unknown:\n%s", logs.String())
	}
}

func TestHermesOwnNotAskedWithoutAVerifiedCopy(t *testing.T) {
	for name, mut := range map[string]func(*harness, *fakeSD){
		"backup off": func(h *harness, _ *fakeSD) { h.cfg.StateDB.Backup = "off" },
		"copy not made": func(_ *harness, sd *fakeSD) {
			sd.backupFn = func(req statedb.BackupReq) (statedb.BackupResult, error) {
				return statedb.BackupResult{Skipped: "only 1 GB free"}, nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, sd := sdHarness(t, v0240)
			h.compactOK(sd)
			sd.own = map[string]statedb.HermesCheck{"default": ownNoWork, "work": ownNoWork}
			mut(h, sd)
			h.con.Keys = []platform.Key{key('y'), key('y')}
			if err := h.run(); err != nil {
				t.Fatalf("err = %v\n%s", err, h.output())
			}
			if len(sd.ownReqs) != 0 {
				t.Errorf("Hermes' own check ran without a verified copy: %d", len(sd.ownReqs))
			}
			h.mustContain("Compact the session database")
		})
	}
}

func TestHermesOwnNotAskedByTheCheckOrWhenNothingIsOffered(t *testing.T) {
	h, sd := sdHarness(t, v0240)
	h.mode = ModeCheck
	unk := statedb.Compaction{Verdict: statedb.Unknown, Reason: "version not read"}
	sd.work = map[string]statedb.Compaction{"default": unk, "work": unk}
	sd.own = map[string]statedb.HermesCheck{"default": ownNoWork, "work": ownNoWork}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if len(sd.ownReqs) != 0 || len(sd.backups) != 0 {
		t.Errorf("the check made a copy or asked Hermes: requests %d, copies %d", len(sd.ownReqs), len(sd.backups))
	}
	if strings.Contains(h.output(), "could not tell") {
		t.Errorf("the check row must not sound alarming\n%s", h.output())
	}
	h.mustContain("is checked with Hermes' own code during the update")

	// An unattended run never asks the question, so it has no use for the answer.
	h2, sd2 := sdHarness(t, v0240)
	h2.cfg.Run.Unattended = true
	h2.con.Keys = []platform.Key{key('y'), key('y')}
	sd2.own = map[string]statedb.HermesCheck{"default": ownNoWork, "work": ownNoWork}
	if err := h2.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h2.output())
	}
	if len(sd2.ownReqs) != 0 {
		t.Errorf("an unattended run asked Hermes: %d", len(sd2.ownReqs))
	}
}
