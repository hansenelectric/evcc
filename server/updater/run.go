//go:build !gokrazy

package updater

import (
	"net/http"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/google/go-github/v32/github"
	"github.com/gorilla/mux"
)

// Run regularly checks version
func Run(log *util.Logger, httpd webServer, auth mux.MiddlewareFunc, outChan chan<- util.Param) {
	u := &watch{
		log:     log,
		outChan: outChan,
		repo:    NewRepo(log, owner, repository),
		evcc:    NewRepo(log, "evcc-io", repository),
		checkC:  make(chan chan error),
	}

	httpd.Router().Methods(http.MethodPost).Path("/api/update/check").Handler(auth(http.HandlerFunc(u.checkHandler)))

	if aptUpdaterEnabled() {
		apt := &aptUpdater{watch: u, interval: time.Second}
		httpd.Router().Methods(http.MethodPost).Path("/api/update").Handler(auth(http.HandlerFunc(apt.updateHandler)))

		// signal update support
		u.Send("hasUpdater", true)
	}

	c := make(chan *github.RepositoryRelease, 1)
	go u.watchReleases(util.Version, c) // endless

	for rel := range c {
		u.Send("availableVersion", *rel.TagName)
	}
}
