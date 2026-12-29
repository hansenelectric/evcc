package core

import (
	"math"
	"slices"
	"time"

	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/types"
	"github.com/evcc-io/evcc/tariff"
	"github.com/samber/lo"
)

// advisory actions for a heater slot
const (
	actionBoost  = "boost"
	actionNormal = "normal"
	actionDim    = "dim"
)

const (
	// heatShiftEfficiency is the share of the energy heated in advance that saves consumption later.
	// Heat leaks and a higher flow temperature costs efficiency, so small price differences are not worth it.
	heatShiftEfficiency = 0.9

	// heaterStates is the resolution of the shifted heat
	heaterStates = 48

	// heaterMinSlots is the number of slots boosting or dimming lasts at least
	heaterMinSlots = 2

	// costs of changing the action and of an active slot as share of the mean hourly heating cost,
	// they keep the plan from chasing small savings and end an action that no longer has an effect
	heaterSwitchShare = 0.05
	heaterActiveShare = 0.01
)

var heaterActions = []string{actionNormal, actionBoost, actionDim}

// heaterPlan is the planned action of a heater per slot
type heaterPlan struct {
	demand  []float64 // forecast demand (Wh)
	actions []string
	energy  []float64 // planned consumption (Wh)
	offset  []float64 // heat in advance at the end of the slot (Wh), negative if postponed
	initial float64   // heat in advance at the start of the plan (Wh)
}

// marginalCosts returns the cost of consuming another Wh in each slot of the solved plan
func marginalCosts(solve optimizerSolve) []float64 {
	req, res := solve.req, solve.res
	ts := req.TimeSeries

	// value of the energy stored in the home batteries: what the least valuable planned discharge
	// saves until the batteries are empty, or what it costs to recharge them
	home := lo.Filter(lo.Range(min(len(req.Batteries), len(res.Batteries))), func(i, _ int) bool {
		return i < len(solve.details.BatteryDetails) && solve.details.BatteryDetails[i].Type == batteryTypeBattery
	})

	stored := math.Inf(1)
	for _, i := range home {
		stored = min(stored, float64(req.Batteries[i].PA)/float64(req.EtaD))
	}

	costs := make([]float64, len(ts.PN))
	for t := len(costs) - 1; t >= 0; t-- {
		pn, pe := float64(ts.PN[t]), float64(ts.PE[t])

		importing := t < len(res.GridImport) && res.GridImport[t] > 1
		exporting := t < len(res.GridExport) && res.GridExport[t] > 1

		var charge, discharge float32
		empty := true
		for _, i := range home {
			b := res.Batteries[i]
			if t < len(b.ChargingPower) && t < len(b.DischargingPower) && t < len(b.StateOfCharge) {
				charge += b.ChargingPower[t]
				discharge += b.DischargingPower[t]
				empty = empty && b.StateOfCharge[t] <= req.Batteries[i].SMin+1
			}
		}

		if empty {
			stored = math.Inf(1)
		}
		if discharge > 1 {
			stored = min(stored, pn)
		}
		if charge > 1 && (importing || exporting) {
			stored = min(stored, lo.Ternary(importing, pn, pe)/float64(req.EtaC*req.EtaD))
		}

		switch {
		case importing:
			costs[t] = pn
		case exporting:
			costs[t] = pe
		default:
			costs[t] = min(stored, pn)
		}
	}

	return costs
}

// planHeater finds the cheapest sequence of boosting, normal operation and dimming. Up to half of the
// mean demand of the given hours may be heated in advance or postponed. Dimming can not save more than
// the demand of a slot, boosting is limited by maxPower (W). The plan does not end with postponed heat.
func planHeater(demand, costs []float64, dt []int, hours, maxPower, offset float64, active string) (heaterPlan, bool) {
	slots := len(demand)
	if slots == 0 || len(costs) != slots || len(dt) != slots {
		return heaterPlan{}, false
	}

	mean := lo.Sum(demand) / (float64(lo.Sum(dt)) / 3600) // W
	limit := mean * hours / 2
	if limit <= 0 || maxPower <= mean {
		return heaterPlan{}, false
	}
	offset = min(max(offset, -limit), limit)

	// apply returns the resulting offset and consumption
	apply := func(t int, offset float64, action string) (float64, float64) {
		switch action {
		case actionBoost:
			room := maxPower*float64(dt[t])/3600 - demand[t]
			res := max(offset, min(offset+heatShiftEfficiency*max(room, 0), limit))
			return res, demand[t] + (res-offset)/heatShiftEfficiency
		case actionDim:
			res := min(offset, max(offset-demand[t], -limit))
			return res, demand[t] - (offset - res)
		default:
			return offset, demand[t]
		}
	}

	hourly := mean * lo.SumBy(costs, math.Abs) / float64(slots)
	step := 2 * limit / heaterStates

	// surcharge for the action following another one
	surcharge := func(t int, prev, next string) float64 {
		var res float64
		if next != prev {
			res += heaterSwitchShare * hourly
		}
		if next != actionNormal {
			res += heaterActiveShare * hourly * float64(dt[t]) / 3600
		}
		return res
	}

	type state struct{ offset, action, run int }
	index := func(s state) int { return (s.offset*len(heaterActions)+s.action)*heaterMinSlots + s.run - 1 }

	// cheapest action for the remaining slots given the offset, previous action and its running slots
	size := (heaterStates + 1) * len(heaterActions) * heaterMinSlots
	future := make([][]float64, slots+1)
	future[slots] = make([]float64, size)
	for o := range heaterStates / 2 {
		for a := range heaterActions {
			for r := 1; r <= heaterMinSlots; r++ {
				future[slots][index(state{o, a, r})] = math.Inf(1)
			}
		}
	}

	// best returns the cheapest next action
	best := func(t int, offset float64, action, run int) (int, float64) {
		next, cost := 0, math.Inf(1)

		for a, name := range heaterActions {
			if a != action && heaterActions[action] != actionNormal && run < heaterMinSlots {
				continue
			}

			res, energy := apply(t, offset, name)
			c := energy*costs[t] + surcharge(t, heaterActions[action], name)

			r := 1
			if a == action {
				r = min(run+1, heaterMinSlots)
			}

			// interpolate between the neighbouring states
			pos := min(max((res+limit)/step, 0), heaterStates)
			low := int(pos)
			if frac := pos - float64(low); frac > 1e-6 {
				c += (1-frac)*future[t+1][index(state{low, a, r})] + frac*future[t+1][index(state{low + 1, a, r})]
			} else {
				c += future[t+1][index(state{low, a, r})]
			}

			if c < cost {
				next, cost = a, c
			}
		}

		return next, cost
	}

	for t := slots - 1; t >= 0; t-- {
		future[t] = make([]float64, size)
		for o := range heaterStates + 1 {
			for a := range heaterActions {
				for r := 1; r <= heaterMinSlots; r++ {
					_, future[t][index(state{o, a, r})] = best(t, float64(o)*step-limit, a, r)
				}
			}
		}
	}

	plan := heaterPlan{demand: demand, initial: offset}

	action, run := max(slices.Index(heaterActions, active), 0), heaterMinSlots
	for t := range slots {
		next, _ := best(t, offset, action, run)
		if next == action {
			run = min(run+1, heaterMinSlots)
		} else {
			action, run = next, 1
		}

		var energy float64
		offset, energy = apply(t, offset, heaterActions[action])

		plan.actions = append(plan.actions, heaterActions[action])
		plan.energy = append(plan.energy, energy)
		plan.offset = append(plan.offset, offset)
	}

	return plan, true
}

// at returns the planned action and the heat in advance (Wh) at the given time
func (p heaterPlan) at(schedule optimizerSchedule, now time.Time) (string, float64) {
	slot := schedule.activeSlot(now)
	if slot < 0 || slot >= len(p.actions) {
		return actionNormal, 0
	}

	start := p.initial
	if slot > 0 {
		start = p.offset[slot-1]
	}

	elapsed := min(max(float64(now.Sub(schedule.timestamps[slot]))/float64(schedule.duration(slot)), 0), 1)

	return p.actions[slot], start + elapsed*(p.offset[slot]-start)
}

// suggestion returns the heater's operating mode for the active slot and its next change
func (p heaterPlan) suggestion(schedule optimizerSchedule, slot int) types.Suggestion {
	if slot < 0 || slot >= len(p.actions) || schedule.duration(slot) <= 0 {
		return types.Suggestion{}
	}

	power := (p.energy[slot] - p.demand[slot]) / schedule.duration(slot).Hours()

	s := types.Suggestion{
		Action:    p.actions[slot],
		Charge:    max(power, 0),
		Discharge: max(-power, 0),
	}

	for i := slot + 1; i < min(schedule.len(), len(p.actions)); i++ {
		if p.actions[i] != s.Action {
			s.NextAction = p.actions[i]
			s.NextStart = schedule.timestamps[i]
			break
		}
	}

	return s
}

// heaterState returns the action and heat in advance (Wh) as of now, assuming that the heater followed
// the last plan. Without a recent plan the heater is neutral.
func (site *Site) heaterState(id int, now time.Time) (string, float64) {
	site.RLock()
	last := site.optimizer.lastSolve
	site.RUnlock()

	if last == nil || now.Sub(last.completed) > 2*tariff.SlotDuration {
		return actionNormal, 0
	}

	return last.heaters[id].at(last.schedule, now)
}

// heaterPlans plans the heaters with flexible demand against the solved plan. The optimizer only
// advises here. While it controls the site, heat that is going to be shifted would have to enter
// the plan for the home battery and vehicles first.
func (site *Site) heaterPlans(solve optimizerSolve, now time.Time) map[int]heaterPlan {
	if site.Automatic() {
		return nil
	}

	var costs []float64
	res := make(map[int]heaterPlan)

	for _, d := range solve.details.DemandDetails {
		if d.loadpoint == nil {
			continue
		}

		id := slices.IndexFunc(site.loadpoints, func(lp *Loadpoint) bool { return lp != nil && d.loadpoint == loadpoint.API(lp) })
		if id < 0 || !site.loadpoints[id].demandShiftable() {
			continue
		}

		if costs == nil {
			costs = marginalCosts(solve)
		}

		lp := site.loadpoints[id]
		demand := lo.Map(d.Values, func(v float32, _ int) float64 { return float64(v) })
		action, offset := site.heaterState(id, now)

		if plan, ok := planHeater(demand, costs, solve.req.TimeSeries.Dt, lp.GetDemandFlexibility(), lp.heaterMaxPower(now), offset, action); ok {
			res[id] = plan
		}
	}

	return res
}
