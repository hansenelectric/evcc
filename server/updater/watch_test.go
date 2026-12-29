package updater

import (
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

func TestWaitForCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		u := &watch{checkC: make(chan struct{}, 1)}
		wait := func() time.Duration {
			start := time.Now()
			u.waitForCheck(start, checkInterval, minCheckInterval)
			return time.Since(start)
		}

		assert.Equal(t, checkInterval, wait(), "regular")

		go func() {
			time.Sleep(time.Minute)
			requestCheck(u) // too soon
			time.Sleep(9 * time.Minute)
			requestCheck(u)
		}()
		assert.Equal(t, 10*time.Minute, wait(), "requested")
	})
}

func TestCheckHandlerDoesNotBlock(t *testing.T) {
	u := &watch{checkC: make(chan struct{}, 1)}
	for range 3 {
		assert.Equal(t, http.StatusNoContent, requestCheck(u))
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRequestedCheckFindsRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			tag     atomic.Value
			stopped atomic.Bool
		)
		tag.Store("0.321.1.C")

		client := github.NewClient(&http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
			if stopped.Load() {
				runtime.Goexit() // watchReleases is endless
			}
			body := "[]"
			if strings.HasSuffix(r.URL.Path, "/releases/latest") {
				body = `{"tag_name":"` + tag.Load().(string) + `"}`
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})})

		u := &watch{
			log:     util.NewLogger("foo"),
			outChan: make(chan util.Param, 10),
			repo:    &Repo{owner: "o", repository: "r", Client: client},
			checkC:  make(chan struct{}, 1),
		}

		out := make(chan *github.RepositoryRelease, 10)
		start := time.Now()
		go u.watchReleases("0.321.1.C", out)

		time.Sleep(5 * time.Minute)
		synctest.Wait()
		assert.Empty(t, out, "installed version is the latest")

		// published while running, found when requested
		tag.Store("0.321.1.D")
		requestCheck(u)
		assert.Equal(t, "0.321.1.D", (<-out).GetTagName())
		assert.Equal(t, 5*time.Minute, time.Since(start))

		// announced once
		time.Sleep(3 * checkInterval)
		synctest.Wait()
		assert.Empty(t, out)

		stopped.Store(true)
		time.Sleep(checkInterval)
	})
}
