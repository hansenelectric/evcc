package core

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func heaterSchedule(start time.Time, slots int) optimizerSchedule {
	var s optimizerSchedule
	for i := range slots {
		s.timestamps = append(s.timestamps, start.Add(time.Duration(i)*tariff.SlotDuration))
		s.dt = append(s.dt, int(tariff.SlotDuration.Seconds()))
	}
	return s
}

// series returns 24 hours of quarter hour slots
func series(f func(hour float64) float64) []float64 {
	return lo.Times(96, func(i int) float64 { return f(float64(i) / slotsPerHour) })
}

func constant(v float64) func(float64) float64 {
	return func(float64) float64 { return v }
}

func TestPlanHeater(t *testing.T) {
	now := time.Now()
	dt := heaterSchedule(now, 96).dt

	// cheap night, expensive evening
	price := series(func(h float64) float64 {
		switch {
		case h >= 2 && h < 5:
			return 0.0005
		case h >= 17 && h < 21:
			return 0.003
		default:
			return 0.0015
		}
	})

	cost := func(energy, costs []float64) float64 {
		return lo.Sum(lo.Map(energy, func(e float64, i int) float64 { return e * costs[i] }))
	}

	check := func(t *testing.T, plan heaterPlan, maxPower, limit float64) {
		t.Helper()

		run := heaterRestSlots
		for i, a := range plan.actions {
			assert.GreaterOrEqual(t, plan.energy[i], -1e-6, "dimming can not save more than the demand")
			assert.LessOrEqual(t, plan.energy[i], max(maxPower/slotsPerHour, plan.demand[i])+1e-6)
			assert.LessOrEqual(t, plan.offset[i], limit+1e-6)
			assert.GreaterOrEqual(t, plan.offset[i], -limit-1e-6)

			if i > 0 && a != plan.actions[i-1] {
				if plan.actions[i-1] == actionNormal {
					assert.GreaterOrEqual(t, run, heaterRestSlots, "slot %d", i)
				}
				run = 0
			}
			run++
			if a != actionNormal {
				assert.LessOrEqual(t, run, 12, "slot %d", i)
			}
		}
		assert.GreaterOrEqual(t, plan.offset[len(plan.offset)-1], -limit/heaterStates*2, "no postponed heat at the end")
	}

	t.Run("steady demand", func(t *testing.T) {
		demand := series(constant(100)) // 400W
		plan, ok := planHeater(demand, price, price, dt, 3, 3, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		check(t, plan, 2000, 600)

		assert.Contains(t, plan.actions[8:20], actionBoost, "cheap night")
		assert.GreaterOrEqual(t, lo.Count(plan.actions[17*4:21*4], actionDim), 11, "expensive evening")
		assert.NotContains(t, plan.actions[17*4:21*4], actionBoost)
		assert.Less(t, cost(plan.energy, price), cost(demand, price))
	})

	t.Run("no demand in the evening", func(t *testing.T) {
		demand := series(func(h float64) float64 { return lo.Ternary(h >= 16 && h < 22, 0.0, 130.0) })
		plan, ok := planHeater(demand, price, price, dt, 3, 3, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		check(t, plan, 2000, lo.Sum(demand)/24*3/2)

		assert.NotContains(t, plan.actions[17*4:21*4], actionDim, "nothing to save")
	})

	t.Run("dimming ends after the given hours", func(t *testing.T) {
		// little demand would take many hours to use up the flexibility
		demand := series(func(h float64) float64 { return lo.Ternary(h >= 12, 20.0, 200.0) })
		costs := series(func(h float64) float64 { return lo.Ternary(h >= 14 && h < 23, 0.003, 0.001) })
		plan, ok := planHeater(demand, costs, costs, dt, 3, 3, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		check(t, plan, 2000, lo.Sum(demand)/24*3/2)
		assert.Contains(t, plan.actions, actionDim)

		// also if it started in an earlier plan
		plan, ok = planHeater(series(constant(100)), series(func(h float64) float64 { return lo.Ternary(h < 1.5, 0.003, 0.001) }), series(func(h float64) float64 { return lo.Ternary(h < 1.5, 0.003, 0.001) }), dt, 3, 3, 2000,
			heaterState{action: actionDim, since: now.Add(-2 * time.Hour), offset: 200}, now)
		require.True(t, ok)
		assert.Equal(t, now.Add(-2*time.Hour), plan.since)
		assert.NotContains(t, plan.actions[4:8], actionDim)
	})

	t.Run("dimming has its own limit", func(t *testing.T) {
		plan, ok := planHeater(series(constant(100)), price, price, dt, 3, 1, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		check(t, plan, 2000, 600)

		assert.Contains(t, plan.actions, actionDim)
		for i := range len(plan.actions) - 4 {
			assert.NotEqual(t, []string{actionDim}, lo.Uniq(plan.actions[i:i+5]), "slot %d", i)
		}
	})

	t.Run("boost only", func(t *testing.T) {
		demand := series(constant(100))
		for _, state := range []heaterState{
			{action: actionNormal},
			{action: actionDim, since: now.Add(-time.Hour), offset: -600}, // just switched off
		} {
			plan, ok := planHeater(demand, price, price, dt, 3, 0, 2000, state, now)
			require.True(t, ok)

			assert.NotContains(t, plan.actions, actionDim)
			assert.Contains(t, plan.actions[8:20], actionBoost, "cheap night")
			assert.GreaterOrEqual(t, lo.Min(plan.offset), 0.0, "nothing is postponed")
			assert.LessOrEqual(t, lo.Max(plan.offset), 1200+1e-6)
			assert.Less(t, cost(plan.energy, price), cost(demand, price))
		}
	})

	t.Run("few and long boosts", func(t *testing.T) {
		// many cheap quarter hours in a row of expensive ones
		costs := lo.Times(96, func(i int) float64 { return lo.Ternary(i%8 == 0, 0.0008, 0.0015) })
		for _, dim := range []float64{0, 3} {
			plan, ok := planHeater(series(constant(100)), costs, costs, dt, 3, dim, 2000, heaterState{action: actionNormal}, now)
			require.True(t, ok)

			var starts int
			for i, a := range plan.actions {
				if a == actionBoost && (i == 0 || plan.actions[i-1] != actionBoost) {
					starts++
					if i+heaterMinSlots <= len(plan.actions) {
						assert.Equal(t, actionBoost, plan.actions[i+heaterMinSlots-1], "slot %d", i)
					}
				}
			}
			assert.LessOrEqual(t, starts, 3)
		}

		// room for an hour
		plan, ok := planHeater(series(constant(100)), price, price, dt, 5, 0, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		first := lo.IndexOf(plan.actions, actionBoost)
		require.GreaterOrEqual(t, first, 0)
		assert.Equal(t, lo.RepeatBy(heaterBoostSlots, func(int) string { return actionBoost }), plan.actions[first:first+heaterBoostSlots])
	})

	t.Run("no boost from the battery", func(t *testing.T) {
		// the battery covers the first half, but boosting would have to be paid at the grid price
		costs := series(func(h float64) float64 { return lo.Ternary(h < 12, 0.0005, 0.0015) })
		for _, dim := range []float64{0, 3} {
			plan, ok := planHeater(series(constant(100)), costs, series(constant(0.0015)), dt, 3, dim, 2000, heaterState{action: actionNormal}, now)
			require.True(t, ok)
			assert.NotContains(t, plan.actions, actionBoost)
		}
	})

	t.Run("constant price", func(t *testing.T) {
		plan, ok := planHeater(series(constant(100)), series(constant(0.0015)), series(constant(0.0015)), dt, 3, 3, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		assert.Equal(t, []string{actionNormal}, lo.Uniq(plan.actions))
	})

	t.Run("small price difference", func(t *testing.T) {
		costs := series(func(h float64) float64 { return lo.Ternary(h < 12, 0.00145, 0.0015) })
		plan, ok := planHeater(series(constant(100)), costs, costs, dt, 3, 3, 2000, heaterState{action: actionNormal}, now)
		require.True(t, ok)
		assert.Equal(t, []string{actionNormal}, lo.Uniq(plan.actions))
	})

	t.Run("postponed heat is recovered", func(t *testing.T) {
		plan, ok := planHeater(series(constant(100)), series(constant(0.0015)), series(constant(0.0015)), dt, 3, 3, 2000, heaterState{action: actionDim, since: now.Add(-time.Hour), offset: -600}, now)
		require.True(t, ok)
		check(t, plan, 2000, 600)
		assert.Contains(t, plan.actions, actionBoost)
	})

	for name, tc := range map[string]struct {
		demand          []float64
		hours, maxPower float64
	}{
		"no slots":         {nil, 3, 2000},
		"no demand":        {series(constant(0)), 3, 2000},
		"no flexibility":   {series(constant(100)), 0, 2000},
		"no room to boost": {series(constant(100)), 3, 400},
	} {
		t.Run(name, func(t *testing.T) {
			_, ok := planHeater(tc.demand, price, price, dt, tc.hours, 3, tc.maxPower, heaterState{action: actionNormal}, now)
			assert.False(t, ok)
		})
	}
}

func TestMarginalCosts(t *testing.T) {
	solve := optimizerSolve{
		req: optimizer.OptimizationInput{
			EtaC: 0.9, EtaD: 0.9,
			TimeSeries: optimizer.TimeSeries{
				PN: []float32{1, 2, 3, 2.5, 2, 4},
				PE: []float32{.1, .2, .3, .4, .5, .6},
			},
			Batteries: []optimizer.BatteryConfig{{SMin: 0, SMax: 10000, PA: 0.45}},
		},
		details: requestDetails{BatteryDetails: []batteryDetail{{Type: batteryTypeBattery}}},
		res: optimizer.OptimizationResult{
			// import, export, battery, battery until empty, import, battery from stored value
			GridImport: []float32{500, 0, 0, 0, 500, 0},
			GridExport: []float32{0, 500, 0, 0, 0, 0},
			Batteries: []optimizer.BatteryResult{{
				ChargingPower:    []float32{0, 0, 0, 0, 0, 0},
				DischargingPower: []float32{0, 0, 500, 500, 0, 0},
				StateOfCharge:    []float32{1000, 1000, 500, 0, 0, 100},
			}},
		},
	}

	costs, boost := marginalCosts(solve)
	assert.InDeltaSlice(t, []float64{1, .2, 2.5, 2.5, 2, .5}, costs, 1e-6)
	assert.InDeltaSlice(t, []float64{1, .2, 3, 2.5, 2, 4}, boost, 1e-6, "not from the battery")
}

func TestHeaterPlanSuggestion(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	schedule := heaterSchedule(start, 5)

	plan := heaterPlan{
		actions: []string{actionBoost, actionNormal, actionDim, actionDim, actionNormal},
		demand:  []float64{100, 100, 100, 100, 100},
		energy:  []float64{600, 100, 0, 0, 100},
	}

	for _, tc := range []struct {
		slot              int
		action, next      string
		start             time.Time
		charge, discharge float64
	}{
		{-1, "", "", time.Time{}, 0, 0},
		{0, actionBoost, actionNormal, schedule.timestamps[1], 2000, 0},
		{1, actionNormal, actionDim, schedule.timestamps[2], 0, 0},
		{2, actionDim, actionNormal, schedule.timestamps[4], 0, 400},
		{4, actionNormal, "", time.Time{}, 0, 0},
		{5, "", "", time.Time{}, 0, 0},
	} {
		s := plan.suggestion(schedule, tc.slot)
		assert.Equal(t, tc.action, s.Action, tc.slot)
		assert.Equal(t, tc.next, s.NextAction, tc.slot)
		assert.Equal(t, tc.start, s.NextStart, tc.slot)
		assert.Equal(t, tc.charge, s.Charge, tc.slot)
		assert.Equal(t, tc.discharge, s.Discharge, tc.slot)
	}
}

func TestHeaterPlanSummary(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)

	plan := heaterPlan{
		actions: []string{actionBoost, actionBoost, actionNormal, actionDim},
		demand:  []float64{100, 100, 100, 100},
		energy:  []float64{500, 400, 100, 0},
	}
	assert.Equal(t, "boost 01.01. 00:00 - 01.01. 00:30 (900Wh, forecast 200Wh), dim 01.01. 00:45 - 01.01. 01:00 (0Wh, forecast 100Wh)",
		plan.summary(heaterSchedule(start, 4)))

	plan.actions = []string{actionNormal, actionNormal, actionNormal, actionNormal}
	assert.Equal(t, actionNormal, plan.summary(heaterSchedule(start, 4)))
}

func TestHeaterPlanHistory(t *testing.T) {
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	require.NoError(t, db.Instance.AutoMigrate(new(metrics.HeaterPlanSlot)))

	start := time.Now().Truncate(tariff.SlotDuration)
	schedule := heaterSchedule(start, 2)
	// started a third ago
	schedule.timestamps[0] = start.Add(5 * time.Minute)
	schedule.dt[0] = 600

	plan := heaterPlan{
		actions: []string{actionBoost, actionNormal},
		demand:  []float64{100, 100},
		energy:  []float64{200, 100},
	}
	require.NoError(t, metrics.PersistHeaterPlan(plan.history("db:1", "Heating", schedule)))
	require.NoError(t, metrics.PersistHeaterPlan(plan.history("db:2", "Hot water", schedule)))

	// a later plan replaces the slots
	plan.actions[1] = actionDim
	require.NoError(t, metrics.PersistHeaterPlan(plan.history("db:1", "Heating", schedule)))

	res, err := metrics.QueryHeaterPlans(start, start.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, res, 4)
	assert.Equal(t, "db:1", res[0].Name)
	assert.True(t, start.Equal(res[0].Start))
	assert.Equal(t, actionBoost, res[0].Action)
	assert.InDelta(t, 300, res[0].Energy, 1e-6, "full slot")
	assert.Equal(t, actionDim, res[2].Action)
	assert.Equal(t, actionNormal, res[3].Action)

	res, err = metrics.QueryHeaterPlans(start.Add(-time.Hour), start)
	require.NoError(t, err)
	assert.Empty(t, res)

	// outdated slots are removed
	old := plan.history("db:3", "Old", heaterSchedule(start.AddDate(0, -6, 0), 1))
	require.NoError(t, metrics.PersistHeaterPlan(old))
	require.NoError(t, metrics.PersistHeaterPlan(plan.history("db:1", "Heating", schedule)))
	res, err = metrics.QueryHeaterPlans(time.Time{}, start)
	require.NoError(t, err)
	assert.Empty(t, res)
}

func TestHeaterState(t *testing.T) {
	now := time.Now()
	neutral := heaterState{action: actionNormal}

	site := &Site{}
	assert.Equal(t, neutral, site.heaterState(1, now), "no plan")

	since := now.Add(-time.Hour)
	solve := &optimizerSolve{
		schedule:  heaterSchedule(now.Add(-tariff.SlotDuration*3/2), 4),
		completed: now.Add(-tariff.SlotDuration),
		heaters: map[int]heaterPlan{
			1: {
				actions: []string{actionNormal, actionBoost, actionNormal, actionNormal},
				offset:  []float64{200, 600, 600, 0},
			},
			2: {
				actions: []string{actionDim, actionDim, actionNormal, actionNormal},
				offset:  []float64{0, 0, 0, 0},
				since:   since,
			},
		},
	}
	site.setLastOptimizerSolve(solve)

	s := site.heaterState(1, now)
	assert.Equal(t, actionBoost, s.action)
	assert.Equal(t, solve.schedule.timestamps[1], s.since)
	assert.InDelta(t, 400, s.offset, 1, "halfway through the second slot")

	assert.Equal(t, heaterState{action: actionDim, since: since}, site.heaterState(2, now), "started before the plan")
	assert.Equal(t, neutral, site.heaterState(0, now), "other loadpoint")

	solve.completed = now.Add(-3 * tariff.SlotDuration)
	assert.Equal(t, neutral, site.heaterState(1, now), "outdated plan")
}

func TestHeaterPlans(t *testing.T) {
	ctx := t.Context()

	heater, err := charger.NewFromConfig(ctx, "sgready", map[string]any{
		"setmode": map[string]any{"source": "js", "script": ""},
	})
	require.NoError(t, err)

	for _, tc := range []struct {
		name      string
		mode      api.ChargeMode
		hours     float64
		automatic bool
		charger   api.Charger
		expected  bool
	}{
		{"normal operation", api.ModeOff, 3, false, heater, true},
		{"smart", api.ModeSmart, 3, false, heater, true},
		{"fast", api.ModeNow, 3, false, heater, false},
		{"disabled", api.ModeSmart, 0, false, heater, false},
		{"optimizer in control", api.ModeSmart, 3, true, heater, false},
		{"not a heater", api.ModeSmart, 3, false, api.NewMockCharger(nil), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.automatic {
				enableAutomatic(t)
			}

			lp := NewLoadpoint(util.NewLogger("foo"), nil)
			lp.charger = tc.charger
			lp.mode = tc.mode
			lp.phases = 1
			lp.phasesConfigured = 1
			lp.minCurrent = 6
			lp.maxCurrent = 16
			lp.demandFlexibility = tc.hours

			site := &Site{log: util.NewLogger("foo"), loadpoints: []*Loadpoint{lp}}

			plans := site.heaterPlans(optimizerSolve{
				req: optimizer.OptimizationInput{TimeSeries: optimizer.TimeSeries{
					Dt: []int{900, 900},
					PN: []float32{1, 1},
					PE: []float32{0, 0},
				}},
				details: requestDetails{DemandDetails: []demandDetail{
					{Type: demandTypeHome, Values: []float32{100, 100}},
					{Type: demandTypeHeating, Values: []float32{100, 100}, loadpoint: lp},
				}},
			}, time.Now())

			plan, ok := plans[0]
			require.Equal(t, tc.expected, ok)
			if ok {
				assert.Equal(t, []string{actionNormal, actionNormal}, plan.actions)
			}
		})
	}
}

func TestMaxDimHours(t *testing.T) {
	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewDatabaseSettingsAdapter("foo"))
	lp.SetDemandFlexibility(3)
	assert.Equal(t, 3.0, lp.GetMaxDimHours(), "same as flexibility unless set")

	_ = loadpoint.DynamicConfig{DemandFlexibility: 4}.Apply(lp) // no charger
	assert.Equal(t, 4.0, lp.GetMaxDimHours(), "not part of the request")

	lp.SetMaxDimHours(0)
	assert.Equal(t, 0.0, lp.GetMaxDimHours())

	lp.SetMaxDimHours(13)
	assert.Equal(t, 0.0, lp.GetMaxDimHours(), "invalid")
}
