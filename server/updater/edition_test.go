package updater

import (
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/stretchr/testify/assert"
)

// edition releases append a fourth segment to the evcc version they are based on
func TestEditionVersionOrder(t *testing.T) {
	versions := []string{"0.321.1-nibe4", "0.321.1", "0.321.1.1", "0.321.1.2", "0.322.0.1"}
	for i := 1; i < len(versions); i++ {
		prev := version.Must(version.NewVersion(versions[i-1]))
		next := version.Must(version.NewVersion(versions[i]))
		assert.True(t, prev.LessThan(next), "%s < %s", prev, next)
	}
}
