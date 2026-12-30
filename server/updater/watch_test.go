package updater

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/evcc-io/evcc/util"
	"github.com/google/go-github/v32/github"
	"github.com/stretchr/testify/assert"
)

func requestCheck(u *watch) int {
	w := httptest.NewRecorder()
	u.checkHandler(w, httptest.NewRequest(http.MethodPost, "/api/update/check", nil))
	return w.Code
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testRepo(owner string, rt roundTripper) *Repo {
	return &Repo{owner: owner, repository: "r", Client: github.NewClient(&http.Client{Transport: rt})}
}

func TestWatchReleases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			edition, evcc   atomic.Value
			failed, stopped atomic.Bool
		)
		edition.Store("2026.12.01")
		evcc.Store(util.EvccVersion)

		rt := func(r *http.Request) (*http.Response, error) {
			if stopped.Load() {
				runtime.Goexit() // watchReleases is endless
			}
			if failed.Load() {
				return nil, errors.New("offline")
			}
			body := "[]"
			switch r.URL.Path {
			case "/repos/he/r/releases/latest":
				body = `{"tag_name":"` + edition.Load().(string) + `"}`
			case "/repos/evcc/r/releases/latest":
				body = `{"tag_name":"` + evcc.Load().(string) + `"}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}

		params := make(chan util.Param, 10)
		u := &watch{
			log:     util.NewLogger("foo"),
			outChan: params,
			repo:    testRepo("he", rt),
			evcc:    testRepo("evcc", rt),
			checkC:  make(chan chan error),
		}

		out := make(chan *github.RepositoryRelease, 10)
		go u.watchReleases("2026.12.01", out)

		time.Sleep(time.Minute)
		assert.Equal(t, http.StatusNoContent, requestCheck(u))
		synctest.Wait()
		assert.Empty(t, out, "up to date")
		assert.Empty(t, params, "up to date")

		// found right away when requested
		edition.Store("2026.12.02")
		start := time.Now()
		assert.Equal(t, http.StatusNoContent, requestCheck(u))
		assert.Equal(t, "2026.12.02", (<-out).GetTagName())
		assert.Zero(t, time.Since(start))
		synctest.Wait()
		assert.Equal(t, util.Param{Key: "releaseNotes", Val: ""}, <-params)

		// official release, found by the regular check
		edition.Store("2026.12.01")
		evcc.Store("999.0.0")
		time.Sleep(checkInterval)
		assert.Equal(t, util.Param{Key: "availableEvccVersion", Val: "999.0.0"}, <-params)
		assert.Empty(t, out)

		failed.Store(true)
		assert.Equal(t, http.StatusBadGateway, requestCheck(u))

		stopped.Store(true)
		time.Sleep(checkInterval)
	})
}
