package updater

import (
	"errors"
	"net/http"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/google/go-github/v32/github"
	"github.com/gorilla/mux"
)

const (
	checkInterval = time.Hour

	// minCheckInterval limits checks requested by the UI, GitHub allows 60 anonymous requests per hour
	minCheckInterval = 2 * time.Minute
)

type webServer interface {
	Router() *mux.Router
}

type watch struct {
	log     *util.Logger
	outChan chan<- util.Param
	repo    *Repo
	checkC  chan struct{}
}

// checkHandler requests a version check. The result is published like for the regular checks.
func (u *watch) checkHandler(w http.ResponseWriter, r *http.Request) {
	select {
	case u.checkC <- struct{}{}:
	default: // already requested
	}

	w.WriteHeader(http.StatusNoContent)
}

// waitForCheck blocks until the next regular check, or an earlier requested one that is not too soon
func (u *watch) waitForCheck(last time.Time, interval, minInterval time.Duration) {
	timer := time.NewTimer(time.Until(last.Add(interval)))
	defer timer.Stop()

	for {
		select {
		case <-timer.C:
			return
		case <-u.checkC:
			if time.Since(last) >= minInterval {
				return
			}
		}
	}
}

func (u *watch) Send(key string, val any) {
	u.outChan <- util.Param{
		Key: key,
		Val: val,
	}
}

func (u *watch) watchReleases(installed string, out chan *github.RepositoryRelease) {
	var known string

	for {
		last := time.Now()
		rel, err := u.findReleaseUpdate(installed)
		if err == nil && rel != nil && *rel.TagName != known {
			known = *rel.TagName
			u.log.INFO.Printf("new version available: %s", known)
			go u.fetchReleaseNotes(installed)
			out <- rel
		}
		if err != nil {
			u.log.ERROR.Printf("version check failed: %v (installed: %s)", err, installed)
		}

		u.waitForCheck(last, checkInterval, minCheckInterval)
	}
}

// findReleaseUpdate validates if updates are available
func (u *watch) findReleaseUpdate(installed string) (*github.RepositoryRelease, error) {
	rel, err := u.repo.GetLatestRelease()
	if err != nil {
		return nil, err
	}

	if rel.TagName == nil {
		return nil, errors.New("untagged release")
	}

	v1, err := parseVersion(installed)
	if err != nil {
		return nil, err
	}

	v2, err := parseVersion(*rel.TagName)
	if err != nil {
		return nil, err
	}

	if v1.LessThan(v2) {
		return rel, nil
	}

	// no update
	return nil, nil
}

// fetchReleaseNotes retrieves release notes up to semver and sends to client
func (u *watch) fetchReleaseNotes(installed string) {
	if notes, err := u.repo.ReleaseNotes(installed); err == nil {
		u.outChan <- util.Param{
			Key: "releaseNotes",
			Val: notes,
		}
	} else {
		u.log.WARN.Printf("couldn't download release notes: %v", err)
	}
}
