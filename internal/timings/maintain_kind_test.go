package timings_test

import (
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/testutil"
	"github.com/cloudn8ive/hermes-safe-update/internal/timings"
)

// A maintain run has its own kind: its records teach only other maintain
// runs, and an update's estimate does not learn from a run that built nothing.
func TestMaintainRecordsTeachOnlyMaintainEstimates(t *testing.T) {
	hist := []timings.Record{rec(timings.KindMaintain, bptr(true), nil, "close", 100, "hooks_offline", 600)}
	tun := defaults()
	steps := timings.UpdateSteps(tun.StepSeconds)

	upd := timings.NewEstimator(timings.KindUpdate, steps, hist, tun, testutil.NewClock(t0))
	near(t, "update close", upd.Estimate("close"), float64(tun.StepSeconds["close"]))

	m := timings.NewEstimator(timings.KindMaintain, steps, hist, tun, testutil.NewClock(t0))
	near(t, "maintain close", m.Estimate("close"), 100)
	near(t, "maintain hooks_offline", m.Estimate("hooks_offline"), 600)
}

// The up-to-date screen turns an update run into a maintain run: the kind
// changes in place and the estimates follow.
func TestSetKindReestimatesFromThatKindsHistory(t *testing.T) {
	hist := []timings.Record{rec(timings.KindMaintain, bptr(true), nil, "close", 100)}
	tun := defaults()
	e := timings.NewEstimator(timings.KindUpdate, timings.UpdateSteps(tun.StepSeconds), hist, tun, testutil.NewClock(t0))
	near(t, "before", e.Estimate("close"), float64(tun.StepSeconds["close"]))
	e.SetKind(timings.KindMaintain)
	near(t, "after", e.Estimate("close"), 100)
}
