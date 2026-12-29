package core

import (
	"fmt"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/core/metrics"
	"github.com/samber/lo"
)

// maxDemandFlexibility bounds the hours of heating demand that may be shifted
const maxDemandFlexibility = 12.0

func validateDemandFlexibility(hours float64) error {
	if !(hours >= 0 && hours <= maxDemandFlexibility) {
		return fmt.Errorf("invalid demand flexibility: %g, must be between 0 and %g hours", hours, maxDemandFlexibility)
	}
	return nil
}

// GetDemandFlexibility returns the hours of heating demand the optimizer may shift, 0 if disabled
func (lp *Loadpoint) GetDemandFlexibility() float64 {
	lp.RLock()
	defer lp.RUnlock()
	return lp.demandFlexibility
}

// SetDemandFlexibility sets the hours of heating demand the optimizer may shift, invalid values are ignored
func (lp *Loadpoint) SetDemandFlexibility(hours float64) {
	if err := validateDemandFlexibility(hours); err != nil {
		lp.log.WARN.Println(err)
		return
	}

	lp.Lock()
	changed := lp.demandFlexibility != hours
	lp.demandFlexibility = hours
	lp.Unlock()

	if changed {
		lp.log.DEBUG.Printf("set demand flexibility: %gh", hours)
		lp.settings.SetFloat(keys.DemandFlexibility, hours)
		lp.triggerOptimizer()
	}
}

func validateMaxDimHours(hours float64) error {
	if !(hours >= 0 && hours <= maxDemandFlexibility) {
		return fmt.Errorf("invalid max dim hours: %g, must be between 0 and %g hours", hours, maxDemandFlexibility)
	}
	return nil
}

// GetMaxDimHours returns the hours the optimizer may dim the heater at a time, 0 if never.
// Unless set it is the same as the demand flexibility.
func (lp *Loadpoint) GetMaxDimHours() float64 {
	lp.RLock()
	defer lp.RUnlock()
	if lp.maxDimHours != nil {
		return *lp.maxDimHours
	}
	return lp.demandFlexibility
}

// SetMaxDimHours sets the hours the optimizer may dim the heater at a time, invalid values are ignored
func (lp *Loadpoint) SetMaxDimHours(hours float64) {
	if err := validateMaxDimHours(hours); err != nil {
		lp.log.WARN.Println(err)
		return
	}

	lp.Lock()
	changed := lp.maxDimHours == nil || *lp.maxDimHours != hours
	lp.maxDimHours = &hours
	lp.Unlock()

	if changed {
		lp.log.DEBUG.Printf("set max dim hours: %gh", hours)
		lp.settings.SetFloat(keys.MaxDimHours, hours)
		lp.triggerOptimizer()
	}
}

// demandShiftable reports a heater that runs on its own when disabled and can be both boosted and
// dimmed, so its demand can be moved in time. Fast mode leaves nothing to shift.
func (lp *Loadpoint) demandShiftable() bool {
	return lp.GetDemandFlexibility() > 0 && lp.GetMode() != api.ModeNow &&
		lp.chargerHasFeature(api.Heating) && lp.chargerHasFeature(api.Continuous) &&
		api.HasCap[api.Dimmer](lp.charger)
}

// heaterAction returns the operating mode of a continuous heater for suggestion comparison
func (lp *Loadpoint) heaterAction() string {
	lp.RLock()
	enabled := lp.enabled
	lp.RUnlock()

	if enabled {
		return actionBoost
	}

	if dimmer, ok := api.Cap[api.Dimmer](lp.charger); ok {
		if dimmed, err := dimmer.Dimmed(); err == nil && dimmed {
			return actionDim
		}
	}

	return actionNormal
}

// heaterMaxPower returns the power (W) a boost can reach. The highest measured slot tells more about
// the heater than the electrical limit of the loadpoint, which is often left at its default.
func (lp *Loadpoint) heaterMaxPower(ts time.Time) float64 {
	limit := lp.EffectiveMaxPower()
	if lp.chargeEnergy == nil {
		return limit
	}

	slots, err := lp.chargeEnergy.SlotEnergies(ts.AddDate(0, 0, -homeProfileDays), ts)
	if err != nil {
		lp.log.DEBUG.Printf("heater max power: %v", err)
		return limit
	}
	if len(slots) == 0 {
		return limit
	}

	peak := lo.MaxBy(slots, func(a, b metrics.SlotEnergy) bool { return a.Energy > b.Energy })

	return min(limit, peak.Energy*1e3*slotsPerHour)
}
