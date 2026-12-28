package core

import (
	"time"

	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/tariff"
	optimizer "github.com/evcc-io/optimizer/client"
	"github.com/samber/lo"
)

// advisory actions for a heater slot
const (
	actionBoost  = "boost"
	actionNormal = "normal"
	actionDim    = "dim"
)

// heatShiftEfficiency is the share of the energy heated in advance that saves consumption later.
// Heat leaks and a higher flow temperature costs efficiency, so small price differences are not worth it.
const heatShiftEfficiency = 0.9

// heaterBattery models the flexibility of a heating demand (Wh per slot) as storage next to the demand:
// charging boosts the heater above its demand, discharging dims it below. The state is neutral at half the
// capacity. Dimming at mean power empties the full capacity within the given hours.
// The offset (Wh) is the energy already heated in advance, negative if postponed.
func heaterBattery(demand []float64, hours, maxPower, offset float64) (optimizer.BatteryConfig, bool) {
	if len(demand) == 0 {
		return optimizer.BatteryConfig{}, false
	}

	mean := lo.Sum(demand) / float64(len(demand)) * slotsPerHour // W
	boost := maxPower - mean

	if mean <= 0 || boost <= 0 {
		return optimizer.BatteryConfig{}, false
	}

	capacity := mean * hours
	neutral := capacity / 2

	// no lasting benefit from ending the horizon with postponed heat
	goal := make([]float32, len(demand))
	goal[len(goal)-1] = float32(neutral)

	return optimizer.BatteryConfig{
		ChargeFromGrid: true,
		SInitial:       float32(min(max(neutral+offset, 0), capacity)),
		SMax:           float32(capacity),
		CMax:           float32(boost),
		DMax:           float32(mean),
		EtaC:           heatShiftEfficiency,
		EtaD:           1,
		SGoal:          goal,
	}, true
}

// heaterOffset returns the energy (Wh) heated in advance as of now, assuming that the heater followed
// the last plan. Without a recent plan the heater is neutral.
func (site *Site) heaterOffset(id int, now time.Time) float64 {
	site.RLock()
	last := site.optimizer.lastSolve
	site.RUnlock()

	if last == nil || now.Sub(last.completed) > 2*tariff.SlotDuration {
		return 0
	}

	for i, detail := range last.details.BatteryDetails {
		if detail.Type != batteryTypeHeater || *detail.loadpoint != id || i >= len(last.res.Batteries) {
			continue
		}

		req, soc := last.req.Batteries[i], last.res.Batteries[i].StateOfCharge

		slot := last.schedule.activeSlot(now)
		if slot < 0 || slot >= len(soc) {
			return 0
		}

		start := req.SInitial
		if slot > 0 {
			start = soc[slot-1]
		}

		elapsed := min(max(float64(now.Sub(last.schedule.timestamps[slot]))/float64(last.schedule.duration(slot)), 0), 1)

		return float64(start) + elapsed*float64(soc[slot]-start) - float64(req.SMax)/2
	}

	return 0
}

// heaterRequest returns the flexibility of a heating demand, false if there is none.
// The optimizer only advises here. While it controls the site, heat that is not going to be
// shifted must not enter the plan for the home battery and vehicles.
func (site *Site) heaterRequest(id int, h heatingDemand, now time.Time) (optimizerBattery, bool) {
	lp := site.loadpoints[id]
	if site.Automatic() || !lp.demandShiftable() {
		return optimizerBattery{}, false
	}

	cfg, ok := heaterBattery(h.values, lp.GetDemandFlexibility(), lp.heaterMaxPower(now), site.heaterOffset(id, now))
	if !ok {
		return optimizerBattery{}, false
	}

	return optimizerBattery{
		cfg: cfg,
		detail: batteryDetail{
			Type:         batteryTypeHeater,
			Title:        lp.GetTitle(),
			loadpoint:    &id,
			controllable: true,
		},
		circuit: lp.GetCircuit(),
	}, true
}

// heaterSlotAction maps a planned slot onto the heater's operating mode
func heaterSlotAction(req optimizer.BatteryConfig, res optimizer.BatteryResult, slot int, slotHours float64) string {
	if slotHours <= 0 || slot >= len(res.ChargingPower) || slot >= len(res.DischargingPower) {
		return actionNormal
	}

	// part-load slots only balance the plan
	switch {
	case float64(res.ChargingPower[slot])/slotHours > float64(req.CMax)/4:
		return actionBoost
	case float64(res.DischargingPower[slot])/slotHours > float64(req.DMax)/4:
		return actionDim
	default:
		return actionNormal
	}
}

// heaterSuggestion returns the heater's operating mode for the active slot and its next change
func heaterSuggestion(req optimizer.BatteryConfig, res optimizer.BatteryResult, schedule optimizerSchedule, slot int) types.Suggestion {
	if slot < 0 || slot >= len(res.ChargingPower) || slot >= len(res.DischargingPower) {
		return types.Suggestion{}
	}

	hours := schedule.duration(slot).Hours()
	if hours <= 0 {
		return types.Suggestion{}
	}

	s := types.Suggestion{
		Action:    heaterSlotAction(req, res, slot, hours),
		Charge:    float64(res.ChargingPower[slot]) / hours,
		Discharge: float64(res.DischargingPower[slot]) / hours,
	}

	for i := slot + 1; i < min(schedule.len(), len(res.ChargingPower)); i++ {
		if action := heaterSlotAction(req, res, i, schedule.duration(i).Hours()); action != s.Action {
			s.NextAction = action
			s.NextStart = schedule.timestamps[i]
			break
		}
	}

	return s
}
