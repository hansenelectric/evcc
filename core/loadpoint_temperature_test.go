package core

import (
	"errors"
	"testing"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/api/implement"
	"github.com/evcc-io/evcc/core/loadpoint"
	"github.com/evcc-io/evcc/core/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

func TestTemperatureRange(t *testing.T) {
	var err error
	charger := struct {
		api.Charger
		implement.Caps
	}{
		api.NewMockCharger(gomock.NewController(t)),
		implement.New(),
	}
	implement.Has(charger, implement.TemperatureLimiter(func() (float64, float64, error) {
		return 20, 38, err
	}))

	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewDatabaseSettingsAdapter("foo"))
	lp.charger = charger

	device := loadpoint.UIConfig{MinTemp: 20, MaxTemp: 38}
	user := loadpoint.UIConfig{MinTemp: 30, MaxTemp: 50}

	assert.Zero(t, lp.effectiveUI())

	lp.publishTemperatureRange()
	assert.Equal(t, device, lp.effectiveUI().UIConfig)
	assert.Zero(t, lp.GetUI(), "device range must not become user setting")

	// last known range is kept on error
	err = errors.New("foo")
	lp.publishTemperatureRange()
	assert.Equal(t, device, lp.effectiveUI().UIConfig)

	// user setting wins until cleared
	lp.SetUI(user)
	assert.Equal(t, user, lp.effectiveUI().UIConfig)
	lp.SetUI(loadpoint.UIConfig{})
	assert.Equal(t, device, lp.effectiveUI().UIConfig)
}

func TestTargetTemperature(t *testing.T) {
	temp := 25.2
	var err error
	charger := struct {
		api.Charger
		implement.Caps
	}{
		api.NewMockCharger(gomock.NewController(t)),
		implement.New(),
	}
	implement.Has(charger, implement.TemperatureTarget(func() (float64, error) {
		return temp, err
	}))

	lp := NewLoadpoint(util.NewLogger("foo"), settings.NewDatabaseSettingsAdapter("foo"))
	lp.charger = charger
	lp.limitSoc = 38

	lp.publishTargetTemperature()
	assert.Equal(t, 25.2, lp.effectiveUI().TargetTemp)
	assert.Equal(t, 38, lp.EffectiveLimitSoc(), "target is display only")

	// an active boost ends at the limit
	temp = 54
	lp.publishTargetTemperature()
	assert.Equal(t, 54.0, lp.effectiveUI().TargetTemp)
	lp.enabled = true
	assert.Equal(t, 38.0, lp.effectiveUI().TargetTemp)
	lp.enabled = false
	temp = 25.2
	lp.publishTargetTemperature()

	// last known target is kept on error
	temp, err = 0, errors.New("foo")
	lp.publishTargetTemperature()
	assert.Equal(t, 25.2, lp.effectiveUI().TargetTemp)
}
