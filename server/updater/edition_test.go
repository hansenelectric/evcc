package updater

import (
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/stretchr/testify/assert"
)

// edition releases append -HE to the evcc version they are based on, further
// releases on the same version append -HE.2, -HE.3 and so on,
// releases for 0.321.1 have a fourth segment instead
func TestEditionVersionOrder(t *testing.T) {
	versions := []string{"0.321.1.1", "0.321.1.2-HE", "0.322.0-HE", "0.322.0-HE.2", "0.322.0-HE.10", "0.322.1-HE"}
	for i := 1; i < len(versions); i++ {
		prev := version.Must(version.NewVersion(versions[i-1]))
		next := version.Must(version.NewVersion(versions[i]))
		assert.True(t, prev.LessThan(next), "%s < %s", prev, next)
	}
}
