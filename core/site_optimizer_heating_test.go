package core

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/charger"
	"github.com/evcc-io/evcc/tariff"
	"github.com/evcc-io/evcc/util"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHeaterBattery(t *testing.T) {
	demand := []float64{100, 200, 300, 200} // 800W mean

	for _, tc := range []struct {
		name              string
		demand            []float64
		maxPower, offset  float64
		ok                bool
		expectedSocInital float32
	}{
		{"neutral", demand, 3000, 0, true, 1200},
		{"heated in advance", demand, 3000, 500, true, 1700},
		{"offset exceeds capacity", demand, 3000, 5000, true, 2400},
		{"postponed beyond capacity", demand, 3000, -5000, true, 0},
		{"no room to boost", demand, 800, 0, false, 0},
		{"no demand", make([]float64, 4), 3000, 0, false, 0},
		{"no slots", nil, 3000, 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, ok := heaterBattery(tc.demand, 3, tc.maxPower, tc.offset)
			require.Equal(t, tc.ok, ok)
			if !ok {
				return
			}

			assert.Equal(t, tc.expectedSocInital, cfg.SInitial)
			assert.Equal(t, float32(2400), cfg.SMax)
			assert.Equal(t, float32(2200), cfg.CMax)
			assert.Equal(t, float32(800), cfg.DMax)
			assert.Equal(t, []float32{0, 0, 0, 1200}, cfg.SGoal)
			assert.False(t, cfg.DischargeToGrid)
		})
	}
}

func heaterSchedule(start time.Time, slots int) optimizerSchedule {
	var s optimizerSchedule
	for i := range slots {
		s.timestamps = append(s.timestamps, start.Add(time.Duration(i)*tariff.SlotDuration))
		s.dt = append(s.dt, int(tariff.SlotDuration.Seconds()))
	}
	return s
}

func TestHeaterSuggestion(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	schedule := heaterSchedule(start, 5)

	req := optimizer.BatteryConfig{CMax: 2000, DMax: 400}
	res := optimizer.BatteryResult{
		// boost, part-load, dim, dim, normal
		ChargingPower:    []float32{500, 50, 0, 0, 0},
		DischargingPower: []float32{0, 0, 100, 100, 5},
	}

	for _, tc := range []struct {
		slot         int
		action, next string
		start        time.Time
	}{
		{-1, "", "", time.Time{}},
		{0, actionBoost, actionNormal, schedule.timestamps[1]},
		{1, actionNormal, actionDim, schedule.timestamps[2]},
		{2, actionDim, actionNormal, schedule.timestamps[4]},
		{4, actionNormal, "", time.Time{}},
		{5, "", "", time.Time{}},
	} {
		s := heaterSuggestion(req, res, schedule, tc.slot)
		assert.Equal(t, tc.action, s.Action, tc.slot)
		assert.Equal(t, tc.next, s.NextAction, tc.slot)
		assert.Equal(t, tc.start, s.NextStart, tc.slot)
	}
}

func TestHeaterOffset(t *testing.T) {
	now := time.Now()
	id := 1

	site := &Site{}
	assert.Zero(t, site.heaterOffset(id, now), "no plan")

	solve := &optimizerSolve{
		schedule:  heaterSchedule(now.Add(-tariff.SlotDuration*3/2), 4),
		completed: now.Add(-tariff.SlotDuration),
		req:       optimizer.OptimizationInput{Batteries: []optimizer.BatteryConfig{{SInitial: 1000, SMax: 2000}}},
		res:       optimizer.OptimizationResult{Batteries: []optimizer.BatteryResult{{StateOfCharge: []float32{1200, 1600, 1600, 1000}}}},
		details:   requestDetails{BatteryDetails: []batteryDetail{{Type: batteryTypeHeater, loadpoint: &id}}},
	}
	site.setLastOptimizerSolve(solve)

	assert.InDelta(t, 400, site.heaterOffset(id, now), 1, "halfway through the second slot")
	assert.Zero(t, site.heaterOffset(0, now), "other loadpoint")

	solve.completed = now.Add(-3 * tariff.SlotDuration)
	assert.Zero(t, site.heaterOffset(id, now), "outdated plan")
}

func TestHeaterRequest(t *testing.T) {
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

			b, ok := site.heaterRequest(0, heatingDemand{lp, []float64{100, 100}}, time.Now())
			require.Equal(t, tc.expected, ok)
			if ok {
				assert.Equal(t, loadpointKey(0), b.detail.key())
				assert.Equal(t, float32(400*tc.hours), b.cfg.SMax)
				assert.False(t, b.detail.controlled(site), "advisory only")
			}
		})
	}
}
