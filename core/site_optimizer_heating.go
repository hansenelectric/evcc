package core

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/metrics"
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

	// heaterMinSlots is the number of slots boosting or dimming lasts at least, boosting lasts up to
	// heaterBoostSlots if there is room for the heat
	heaterMinSlots   = 2
	heaterBoostSlots = 4

	// heaterRestSlots is the number of slots of normal operation before the next boost or dim
	heaterRestSlots = 4

	// costs of changing the action and of an active slot as share of the mean hourly heating cost,
	// they keep the plan from chasing small savings and end an action that no longer has an effect
	heaterSwitchShare = 0.05
	// a boost usually starts the compressor, frequent starts wear it
	heaterStartShare  = 0.4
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
	since   time.Time // when the action of the first slot started
}

// marginalCosts returns the cost of consuming another Wh in each slot of the solved plan, and of a Wh
// for boosting. The home battery must not be drained to heat in advance, so unless there is surplus
// boosting has to pay the grid price.
func marginalCosts(solve optimizerSolve) ([]float64, []float64) {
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
	boost := make([]float64, len(ts.PN))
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

		boost[t] = pn
		if !importing && (exporting || charge > 1) {
			boost[t] = costs[t]
		}
	}

	return costs, boost
}

// planHeater finds the cheapest sequence of boosting, normal operation and dimming. Up to half of the
// mean demand of the given hours may be heated in advance or postponed. Boosting and dimming end when
// that is used up, and after the given hours or dimHours at the latest: the heater would not stop by itself.
// Without dimming all of it may be heated in advance, and normal operation then needs less.
// Dimming can not save more than the demand of a slot, boosting is limited by maxPower (W). The plan
// does not end with postponed heat. boostCosts apply to the consumption above the demand.
func planHeater(demand, costs, boostCosts []float64, dt []int, hours, dimHours, maxPower float64, state heaterState, now time.Time) (heaterPlan, bool) {
	slots := len(demand)
	if slots == 0 || len(costs) != slots || len(boostCosts) != slots || len(dt) != slots {
		return heaterPlan{}, false
	}

	mean := lo.Sum(demand) / (float64(lo.Sum(dt)) / 3600) // W
	low, high := -mean*hours/2, mean*hours/2
	if dimHours <= 0 {
		low, high = 0, mean*hours
	}
	if high <= 0 || maxPower <= mean {
		return heaterPlan{}, false
	}
	offset := min(max(state.offset, low), high)

	// apply returns the resulting offset and consumption
	apply := func(t int, offset float64, action string) (float64, float64) {
		switch action {
		case actionBoost:
			room := maxPower*float64(dt[t])/3600 - demand[t]
			res := max(offset, min(offset+heatShiftEfficiency*max(room, 0), high))
			return res, demand[t] + (res-offset)/heatShiftEfficiency
		case actionDim:
			res := min(offset, max(offset-demand[t], low))
			return res, demand[t] - (offset - res)
		default:
			if dimHours > 0 {
				return offset, demand[t]
			}
			used := min(offset, demand[t])
			return offset - used, demand[t] - used
		}
	}

	// effective reports if at least half of the slot's shift fits
	effective := func(t int, offset float64, action string) bool {
		switch action {
		case actionBoost:
			return high-offset >= heatShiftEfficiency*max(maxPower*float64(dt[t])/3600-demand[t], 0)/2
		case actionDim:
			return dimHours > 0 && offset-low >= demand[t]/2
		default:
			return true
		}
	}

	// maxSlots is the number of slots an action may last, by heaterActions
	maxSlots := []int{
		math.MaxInt,
		max(int(hours*slotsPerHour), heaterMinSlots),
		max(int(dimHours*slotsPerHour), heaterMinSlots),
	}

	// a boost lasts as long as there is room for its heat, up to heaterBoostSlots
	room := (high - low) / (heatShiftEfficiency * (maxPower - mean) / slotsPerHour)
	minSlots := []int{0, min(max(int(room), heaterMinSlots), heaterBoostSlots, maxSlots[1]), heaterMinSlots}

	hourly := mean * lo.SumBy(costs, math.Abs) / float64(slots)
	step := (high - low) / heaterStates

	// surcharge for the action following another one
	surcharge := func(t int, prev, next string) float64 {
		var res float64
		if next != prev {
			res += heaterSwitchShare * hourly
			if next == actionBoost {
				res += heaterStartShare * hourly
			}
		}
		if next != actionNormal {
			res += heaterActiveShare * hourly * float64(dt[t]) / 3600
		}
		return res
	}

	// running slots are counted up to where they no longer matter
	maxRun := max(maxSlots[1], maxSlots[2], heaterRestSlots)

	type node struct{ offset, action, run int }
	index := func(s node) int { return (s.offset*len(heaterActions)+s.action)*maxRun + s.run - 1 }

	// cheapest action for the remaining slots given the offset, previous action and its running slots
	size := (heaterStates + 1) * len(heaterActions) * maxRun
	future := make([][]float64, slots+1)
	future[slots] = make([]float64, size)
	for o := range heaterStates + 1 {
		if low+float64(o)*step > -step/2 {
			break
		}
		for a := range heaterActions {
			for r := 1; r <= maxRun; r++ {
				future[slots][index(node{o, a, r})] = math.Inf(1)
			}
		}
	}

	// allowed reports if the action may follow the running one
	allowed := func(t int, offset float64, action, run, next int) bool {
		switch {
		case next == action && run < minSlots[action]:
			return true
		case !effective(t, offset, heaterActions[next]):
			return false
		case next == action:
			return run < maxSlots[action]
		case heaterActions[action] == actionNormal:
			return run >= heaterRestSlots
		case heaterActions[next] == actionNormal:
			return run >= minSlots[action]
		default:
			return run >= minSlots[action]
		}
	}

	// best returns the cheapest next action
	best := func(t int, offset float64, action, run int) (int, float64) {
		next, cost := 0, math.Inf(1)

		for a, name := range heaterActions {
			if !allowed(t, offset, action, run, a) {
				continue
			}

			res, energy := apply(t, offset, name)
			c := min(energy, demand[t])*costs[t] + max(energy-demand[t], 0)*boostCosts[t] + surcharge(t, heaterActions[action], name)

			r := 1
			if a == action {
				r = min(run+1, maxRun)
			}

			// interpolate between the neighbouring states
			pos := min(max((res-low)/step, 0), heaterStates)
			lower := int(pos)
			if frac := pos - float64(lower); frac > 1e-6 {
				c += (1-frac)*future[t+1][index(node{lower, a, r})] + frac*future[t+1][index(node{lower + 1, a, r})]
			} else {
				c += future[t+1][index(node{lower, a, r})]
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
				for r := 1; r <= maxRun; r++ {
					_, future[t][index(node{o, a, r})] = best(t, low+float64(o)*step, a, r)
				}
			}
		}
	}

	action := max(slices.Index(heaterActions, state.action), 0)
	run := min(max(int(now.Sub(state.since).Round(tariff.SlotDuration)/tariff.SlotDuration), 1), maxRun)

	plan := heaterPlan{demand: demand, initial: offset, since: now}
	for t := range slots {
		next, _ := best(t, offset, action, run)
		if next == action {
			if t == 0 {
				plan.since = state.since
			}
			run = min(run+1, maxRun)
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

// heaterState is the state of a heater that follows its plan
type heaterState struct {
	action string
	since  time.Time // start of the action, zero if long ago
	offset float64   // heat in advance (Wh)
}

// at returns the planned state at the given time
func (p heaterPlan) at(schedule optimizerSchedule, now time.Time) heaterState {
	slot := schedule.activeSlot(now)
	if slot < 0 || slot >= len(p.actions) {
		return heaterState{action: actionNormal}
	}

	start := p.initial
	if slot > 0 {
		start = p.offset[slot-1]
	}

	elapsed := min(max(float64(now.Sub(schedule.timestamps[slot]))/float64(schedule.duration(slot)), 0), 1)

	since := p.since
	for i := slot; i > 0; i-- {
		if p.actions[i] != p.actions[i-1] {
			since = schedule.timestamps[i]
			break
		}
	}

	return heaterState{
		action: p.actions[slot],
		since:  since,
		offset: start + elapsed*(p.offset[slot]-start),
	}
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

// history returns the slots of the plan for the database. The first slot has already started and is
// scaled to its full duration.
func (p heaterPlan) history(name, title string, schedule optimizerSchedule) []metrics.HeaterPlanSlot {
	return lo.Times(min(schedule.len(), len(p.actions)), func(i int) metrics.HeaterPlanSlot {
		scale := 1.0
		if d := schedule.duration(i); d > 0 {
			scale = float64(tariff.SlotDuration) / float64(d)
		}

		return metrics.HeaterPlanSlot{
			Name:   name,
			Title:  title,
			Start:  schedule.timestamps[i].Truncate(tariff.SlotDuration),
			Action: p.actions[i],
			Energy: p.energy[i] * scale,
			Demand: p.demand[i] * scale,
		}
	})
}

// summary lists the planned periods and their consumption compared to the forecast demand
func (p heaterPlan) summary(schedule optimizerSchedule) string {
	var res []string

	for i := 0; i < min(schedule.len(), len(p.actions)); {
		j, demand, energy := i, 0.0, 0.0
		for ; j < min(schedule.len(), len(p.actions)) && p.actions[j] == p.actions[i]; j++ {
			demand += p.demand[j]
			energy += p.energy[j]
		}

		if p.actions[i] != actionNormal {
			const layout = "02.01. 15:04"
			res = append(res, fmt.Sprintf("%s %s - %s (%.0fWh, forecast %.0fWh)", p.actions[i],
				schedule.timestamps[i].Local().Format(layout), schedule.end(j-1).Local().Format(layout), energy, demand))
		}
		i = j
	}

	if len(res) == 0 {
		return actionNormal
	}

	return strings.Join(res, ", ")
}

// heaterState returns the state as of now, assuming that the heater followed the last plan.
// Without a recent plan the heater is neutral.
func (site *Site) heaterState(id int, now time.Time) heaterState {
	site.RLock()
	last := site.optimizer.lastSolve
	site.RUnlock()

	if last == nil || now.Sub(last.completed) > 2*tariff.SlotDuration {
		return heaterState{action: actionNormal}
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

	var costs, boostCosts []float64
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
			costs, boostCosts = marginalCosts(solve)
		}

		lp := site.loadpoints[id]
		demand := lo.Map(d.Values, func(v float32, _ int) float64 { return float64(v) })
		if plan, ok := planHeater(demand, costs, boostCosts, solve.req.TimeSeries.Dt, lp.GetDemandFlexibility(), lp.GetMaxDimHours(), lp.heaterMaxPower(now), site.heaterState(id, now), now); ok {
			res[id] = plan
			lp.log.DEBUG.Printf("heater plan: %s", plan.summary(solve.schedule))
			if err := metrics.PersistHeaterPlan(plan.history(lp.GetChargerRef(), lp.GetTitle(), solve.schedule)); err != nil {
				lp.log.ERROR.Printf("heater plan: %v", err)
			}
		}
	}

	return res
}
