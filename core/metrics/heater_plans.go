package metrics

import (
	"time"

	"github.com/evcc-io/evcc/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// heaterPlanRetention is how long the planned heater slots are kept
const heaterPlanRetention = 90 * 24 * time.Hour

// HeaterPlanSlot is what the optimizer planned last for a heater in a 15min slot. Together with the
// energy history it allows comparing the plan with what the heater did.
type HeaterPlanSlot struct {
	Name      string    `json:"name" gorm:"column:name;primaryKey"`
	Timestamp int64     `json:"-" gorm:"column:ts;primaryKey;autoIncrement:false"` // start of 15min slot
	Start     time.Time `json:"start" gorm:"-"`
	Title     string    `json:"title" gorm:"column:title"`
	Action    string    `json:"action" gorm:"column:action"`
	Energy    float64   `json:"energy" gorm:"column:energy"` // planned consumption (Wh)
	Demand    float64   `json:"demand" gorm:"column:demand"` // forecast demand (Wh)
}

func (HeaterPlanSlot) TableName() string {
	return "heater_plans"
}

func init() {
	db.Register(func(db *gorm.DB) error {
		return db.AutoMigrate(new(HeaterPlanSlot))
	})
}

// PersistHeaterPlan stores planned slots, replacing earlier plans for them
func PersistHeaterPlan(slots []HeaterPlanSlot) error {
	if db.Instance == nil || len(slots) == 0 {
		return nil
	}

	for i := range slots {
		slots[i].Timestamp = slots[i].Start.Unix()
	}

	return db.Instance.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("ts < ?", time.Now().Add(-heaterPlanRetention).Unix()).Delete(new(HeaterPlanSlot)).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&slots).Error
	})
}

// QueryHeaterPlans returns the planned slots starting in [from,to)
func QueryHeaterPlans(from, to time.Time) ([]HeaterPlanSlot, error) {
	res := []HeaterPlanSlot{}

	tx := db.Instance.Order("ts, name")
	if !from.IsZero() {
		tx = tx.Where("ts >= ?", from.Unix())
	}
	if !to.IsZero() {
		tx = tx.Where("ts < ?", to.Unix())
	}
	if err := tx.Find(&res).Error; err != nil {
		return nil, err
	}

	for i := range res {
		res[i].Start = time.Unix(res[i].Timestamp, 0)
	}
	return res, nil
}
