package updater

import (
	"fmt"
	"regexp"

	"github.com/hashicorp/go-version"
)

var editionVersion = regexp.MustCompile(`^(\d+\.\d+\.\d+)\.([A-Z])$`)

// parseVersion parses release versions. Edition releases append a letter to the evcc version they are
// based on: 0.322.0.A, 0.322.0.B. They are newer than the first releases, 0.321.1.1 to 0.321.1.3-HE.
func parseVersion(v string) (*version.Version, error) {
	if m := editionVersion.FindStringSubmatch(v); m != nil {
		v = fmt.Sprintf("%s.%d", m[1], 100+m[2][0]-'A')
	}
	return version.NewVersion(v)
}
