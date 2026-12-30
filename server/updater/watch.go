package updater

import (
	"errors"
	"net/http"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/util"
	"github.com/google/go-github/v32/github"
	"github.com/gorilla/mux"
)

// checkInterval is the time between regular checks, the UI can request one at any time
const checkInterval = 24 * time.Hour

type webServer interface {
	Router() *mux.Router
}

type watch struct {
	log     *util.Logger
	outChan chan<- util.Param
	repo    *Repo
	evcc    *Repo // official releases
	checkC  chan chan error
}

func (u *watch) Send(key string, val any) {
	u.outChan <- util.Param{
		Key: key,
		Val: val,
	}
}

// checkHandler checks for new versions. They are published like for the regular checks.
func (u *watch) checkHandler(w http.ResponseWriter, r *http.Request) {
	done := make(chan error, 1)

	select {
	case u.checkC <- done:
	case <-r.Context().Done():
		return
	}

	select {
	case err := <-done:
		if err != nil {
			http.Error(w, "version check failed", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case <-r.Context().Done():
	}
}

func (u *watch) watchReleases(installed string, out chan *github.RepositoryRelease) {
	tick := time.NewTicker(checkInterval)

	var done chan error
	for {
		err := u.check(installed, out)
		if err != nil {
			u.log.ERROR.Printf("version check failed: %v (installed: %s)", err, installed)
		}
		if done != nil {
			done <- err
		}

		select {
		case <-tick.C:
			done = nil
		case done = <-u.checkC:
		}
	}
}

// check publishes newer versions
func (u *watch) check(installed string, out chan *github.RepositoryRelease) error {
	rel, err := findReleaseUpdate(u.repo, installed)
	if rel != nil {
		u.log.INFO.Printf("new version available: %s", rel.GetTagName())
		go u.fetchReleaseNotes(installed)
		out <- rel
	}

	if u.evcc == nil {
		return err
	}

	rel, evccErr := findReleaseUpdate(u.evcc, util.EvccVersion)
	if rel != nil {
		u.log.INFO.Printf("new official evcc version available: %s", rel.GetTagName())
		u.Send(keys.AvailableEvccVersion, rel.GetTagName())
	}

	return errors.Join(err, evccErr)
}

// findReleaseUpdate validates if updates are available
func findReleaseUpdate(repo *Repo, installed string) (*github.RepositoryRelease, error) {
	rel, err := repo.GetLatestRelease()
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
