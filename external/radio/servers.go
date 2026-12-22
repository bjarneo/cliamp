package radio

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

// serverWait limits the wait for the start of a response while another server
// can answer instead. The last server gets the full time of catalogClient, so a
// slow connection still works.
const serverWait = 4 * time.Second

var catalogServers = newServerList()

// serverList holds the names of the Radio Browser servers. Each server has the
// whole directory. A request asks them in order until one answers.
type serverList struct {
	mu    sync.Mutex
	hosts []string
}

// newServerList returns the servers in a random order, as the directory asks
// its clients to do. The last name stands for all servers that run now, so it
// still works after other servers replace the named ones.
func newServerList() *serverList {
	hosts := []string{"de1.api.radio-browser.info", "fi1.api.radio-browser.info"}
	rand.Shuffle(len(hosts), func(i, j int) { hosts[i], hosts[j] = hosts[j], hosts[i] })
	return &serverList{hosts: append(hosts, "all.api.radio-browser.info")}
}

func (l *serverList) order() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.hosts)
}

// demote puts a server that failed behind the others, so the next request
// starts at one that works.
func (l *serverList) demote(host string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i := slices.Index(l.hosts, host); i >= 0 {
		l.hosts = append(slices.Delete(l.hosts, i, i+1), host)
	}
}

// fetchCatalog reads path from the directory under ctx. When a server fails, it
// asks the next one.
func fetchCatalog(ctx context.Context, path string) ([]byte, error) {
	hosts := catalogServers.order()
	for i, host := range hosts {
		last := i == len(hosts)-1
		body, err := fetchFrom(ctx, "https://"+host+"/json"+path, last)
		if err == nil || !serverFailed(err) || errors.Is(ctx.Err(), context.Canceled) {
			return body, err
		}
		catalogServers.demote(host)
		if last || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, errors.New("no servers")
}

// fetchFrom reads u from one server. It waits serverWait for the response to
// start, except when the server is the last one.
func fetchFrom(ctx context.Context, u string, last bool) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wait := time.AfterFunc(serverWait, cancel)
	if last {
		wait.Stop()
	}
	resp, err := get(ctx, catalogClient, u)
	wait.Stop()
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return httpclient.ReadBody(resp.Body, maxCatalogBody)
}

// statusError is a response with a status other than 200.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", int(e)) }

// serverFailed reports whether another server can answer the request that
// failed with err: this one gave no complete answer, or a 5xx status.
func serverFailed(err error) bool {
	if status, ok := errors.AsType[statusError](err); ok {
		return status >= 500
	}
	return !errors.Is(err, httpclient.ErrTooLarge)
}
