//go:build !gokrazy

package updater

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSystemd struct {
	sync.Mutex
	id, state string
}

func (f *fakeSystemd) set(id, state string) {
	f.Lock()
	defer f.Unlock()
	f.id, f.state = id, state
}

func (f *fakeSystemd) systemctl(args ...string) (string, error) {
	f.Lock()
	defer f.Unlock()
	if args[2] == "--property=InvocationID" {
		return f.id, nil
	}
	return f.state, nil
}

func setup(t *testing.T, request string) (*aptUpdater, *fakeSystemd, chan util.Param) {
	oldSystemctl, oldRequest := systemctl, updateRequest
	t.Cleanup(func() { systemctl, updateRequest = oldSystemctl, oldRequest })

	fake := &fakeSystemd{id: "old", state: "inactive"}
	systemctl, updateRequest = fake.systemctl, request

	out := make(chan util.Param, 10)
	return &aptUpdater{
		watch:    &watch{log: util.NewLogger("foo"), outChan: out},
		interval: time.Millisecond,
	}, fake, out
}

func post(u *aptUpdater) int {
	w := httptest.NewRecorder()
	u.updateHandler(w, httptest.NewRequest(http.MethodPost, "/api/update", nil))
	return w.Code
}

func TestAptUpdate(t *testing.T) {
	for state, expected := range map[string]string{
		"failed":   "see journalctl -u evcc-update.service",
		"inactive": "no newer package found",
	} {
		t.Run(state, func(t *testing.T) {
			request := filepath.Join(t.TempDir(), "request")
			u, fake, out := setup(t, request)

			require.Equal(t, http.StatusNoContent, post(u))
			assert.FileExists(t, request)
			assert.Equal(t, util.Param{Key: "uploadError", Val: ""}, <-out)

			// second request is rejected while running
			fake.set("new", "activating")
			assert.Equal(t, http.StatusConflict, post(u))

			fake.set("new", state)
			assert.Equal(t, util.Param{Key: "uploadError", Val: expected}, <-out)
			assert.Eventually(t, func() bool { return !u.running.Load() }, time.Second, time.Millisecond)
		})
	}
}

func TestAptUpdateRequestFailure(t *testing.T) {
	u, _, _ := setup(t, filepath.Join(t.TempDir(), "missing", "request"))

	assert.Equal(t, http.StatusInternalServerError, post(u))
	assert.False(t, u.running.Load())
}
