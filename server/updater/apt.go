//go:build !gokrazy

package updater

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

const (
	updatePath    = "evcc-update.path"
	updateService = "evcc-update.service"

	updateTimeout = 20 * time.Minute
)

// updateRequest is watched by evcc-update.path
var updateRequest = "/var/lib/evcc/update-request"

// systemctl queries systemd, no privileges required
var systemctl = func(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "systemctl", args...).Output()
	return strings.TrimSpace(string(out)), err
}

// aptUpdater delegates the package update to a root-owned systemd unit.
// evcc itself stays unprivileged and can only trigger it.
type aptUpdater struct {
	*watch
	interval time.Duration
	running  atomic.Bool
}

// aptUpdaterEnabled reports if the user has enabled updates from the UI
func aptUpdaterEnabled() bool {
	state, err := systemctl("is-active", updatePath)
	return err == nil && state == "active"
}

func (u *aptUpdater) updateHandler(w http.ResponseWriter, r *http.Request) {
	if !u.running.CompareAndSwap(false, true) {
		http.Error(w, "update already running", http.StatusConflict)
		return
	}

	previous, err := invocation()
	if err == nil {
		err = os.WriteFile(updateRequest, nil, 0o644)
	}
	if err != nil {
		u.running.Store(false)
		u.log.ERROR.Printf("update failed: %v", err)
		http.Error(w, "update failed", http.StatusInternalServerError)
		return
	}

	u.log.INFO.Println("update requested by user")
	u.Send("uploadError", "")

	go func() {
		defer u.running.Store(false)

		// a successful update restarts evcc, getting a result means that it did not happen
		if err := u.wait(previous); err != nil {
			u.log.ERROR.Printf("update failed: %v", err)
			u.Send("uploadError", err.Error())
		}
	}()

	w.WriteHeader(http.StatusNoContent)
}

// invocation returns the id of the most recent update run, empty if there is none
func invocation() (string, error) {
	return systemctl("show", updateService, "--property=InvocationID", "--value")
}

// wait blocks until the update run following the previous one has ended
func (u *aptUpdater) wait(previous string) error {
	deadline := time.Now().Add(updateTimeout)

	for time.Now().Before(deadline) {
		time.Sleep(u.interval)

		id, err := invocation()
		if err != nil || id == previous {
			continue
		}

		state, err := systemctl("show", updateService, "--property=ActiveState", "--value")
		if err != nil {
			continue
		}

		switch state {
		case "failed":
			return errors.New("see journalctl -u " + updateService)
		case "inactive":
			return errors.New("no newer package found")
		}
	}

	return errors.New("timeout")
}
