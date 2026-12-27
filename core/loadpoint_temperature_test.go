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
	assert.Equal(t, device, lp.effectiveUI())
	assert.Zero(t, lp.GetUI(), "device range must not become user setting")

	// last known range is kept on error
	err = errors.New("foo")
	lp.publishTemperatureRange()
	assert.Equal(t, device, lp.effectiveUI())

	// user setting wins until cleared
	lp.SetUI(user)
	assert.Equal(t, user, lp.effectiveUI())
	lp.SetUI(loadpoint.UIConfig{})
	assert.Equal(t, device, lp.effectiveUI())
}
