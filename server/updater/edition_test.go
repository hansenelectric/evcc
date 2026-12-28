package updater

import (
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/stretchr/testify/assert"
)

// edition releases append -he.<build> to the evcc version they are based on,
// releases for 0.321.1 have a fourth segment instead
func TestEditionVersionOrder(t *testing.T) {
	versions := []string{"0.321.1.1", "0.321.1.2", "0.322.0-he.1", "0.322.0-he.2", "0.322.0-he.10", "0.322.1-he.1"}
	for i := 1; i < len(versions); i++ {
		prev := version.Must(version.NewVersion(versions[i-1]))
		next := version.Must(version.NewVersion(versions[i]))
		assert.True(t, prev.LessThan(next), "%s < %s", prev, next)
	}
}
