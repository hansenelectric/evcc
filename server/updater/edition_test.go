package updater

import (
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEditionVersionOrder(t *testing.T) {
	versions := []string{"0.321.1", "0.321.1.1", "0.321.1.2-HE", "0.321.1.3-HE", "0.321.1.A", "0.321.1.B", "0.321.1.Z", "0.322.0", "0.322.0.A", "0.322.1.A", "2026.12.01", "2026.12.02", "2026.12.10", "2027.01.01"}
	for i := 1; i < len(versions); i++ {
		prev, err := parseVersion(versions[i-1])
		require.NoError(t, err)
		next, err := parseVersion(versions[i])
		require.NoError(t, err)
		assert.True(t, prev.LessThan(next), "%s < %s", versions[i-1], versions[i])
	}
}

// 0.321.1.A is published as 0.321.1.3-HE, releases before it can not read letters
func TestFirstLetterRelease(t *testing.T) {
	_, err := version.NewVersion("0.321.1.A")
	assert.Error(t, err)

	installed := version.Must(version.NewVersion("0.321.1.2-HE"))
	assert.True(t, installed.LessThan(version.Must(version.NewVersion("0.321.1.3-HE"))))
}
