package main

import (
	"path/filepath"
	"testing"
)

// sessionIndexTest: the per-user session index keeps every sign-in, however
// many happen at once, so that logout-all ends each one. The Redis store runs
// against miniredis: the index commands are the real ones, the race between
// replicas is real network round trips.
const sessionIndexTest = `package http

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// slowStore is a session store with no set commands whose reads take a
// moment, as a store across the network does.
type slowStore struct{ *clockStore }

func (s slowStore) Get(ctx context.Context, key string) ([]byte, error) {
	time.Sleep(2 * time.Millisecond)
	return s.clockStore.Get(ctx, key)
}

// redisSessions puts the session store on a fresh miniredis through
// SetRedisClient, as the generated main does.
func redisSessions(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	SetAuthSessionStore(nil)
	SetRedisClient(client)
	t.Cleanup(func() {
		SetRedisClient(nil)
		_ = client.Close()
	})
	return mr
}

// signInsAtOnce signs userID in n times at the same moment, every fourth one
// as a header session, and returns the request header of each session.
func (f *credFixture) signInsAtOnce(t *testing.T, userID string, n int) []http.Header {
	t.Helper()
	headers := make([]http.Header, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if i%4 == 0 {
				rec := f.do(http.MethodPost, "/auth/support", ` + "`" + `{"code":"` + "`" + `+userID+` + "`" + `"}` + "`" + `, nil)
				var body struct {
					SessionToken string ` + "`json:\"sessionToken\"`" + `
				}
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.SessionToken == "" {
					t.Errorf("support session %d: %d %s", i, rec.Code, rec.Body.String())
					return
				}
				headers[i] = http.Header{"X-Auth-Session": {body.SessionToken}}
				return
			}
			rec := f.do(http.MethodPost, "/auth/login", ` + "`" + `{"email":"` + "`" + `+userID+` + "`" + `"}` + "`" + `, nil)
			for _, c := range rec.Result().Cookies() {
				if c.Name == authSessionCookieName && c.MaxAge > 0 {
					headers[i] = cookieHeader(c.Value)
				}
			}
			if rec.Code != http.StatusOK || headers[i] == nil {
				t.Errorf("login %d: %d %s", i, rec.Code, rec.Body.String())
			}
		}()
	}
	close(start)
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	return headers
}

// logoutAllEndsEvery signs in n times at once, checks each session works,
// ends them all from one of them and checks that none is left. filed, when
// given, looks at the index before logout-all.
func logoutAllEndsEvery(t *testing.T, f *credFixture, n int, filed func()) {
	t.Helper()
	headers := f.signInsAtOnce(t, "u1", n)
	if filed != nil {
		filed()
	}
	for i, h := range headers {
		if rec := f.do(http.MethodGet, "/me", "", h); rec.Code != http.StatusOK {
			t.Fatalf("session %d before logout-all: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if rec := f.do(http.MethodPost, "/auth/logout-all", "{}", headers[1]); rec.Code != http.StatusOK {
		t.Fatalf("logout-all: %d %s", rec.Code, rec.Body.String())
	}
	alive := 0
	for _, h := range headers {
		if rec := f.do(http.MethodGet, "/me", "", h); rec.Code != http.StatusUnauthorized {
			alive++
		}
	}
	if alive > 0 {
		t.Fatalf("%d of %d sessions signed in at once outlived logout-all", alive, n)
	}
}

func TestSessionIndexRedisKeepsParallelSignIns(t *testing.T) {
	f := newCredFixture(t)
	mr := redisSessions(t)
	logoutAllEndsEvery(t, f, 32, func() {
		// A Redis set: the store adds to it in one command, whichever
		// replica signs in, which no lock in one process can promise.
		members, err := mr.Members("user_session_set:u1")
		if err != nil || len(members) != 32 {
			t.Fatalf("the index set holds %d sessions (%v), want 32", len(members), err)
		}
		if ttl := mr.TTL("user_session_set:u1"); ttl <= 0 {
			t.Fatalf("the index set has no expiry (%v)", ttl)
		}
	})
}

func TestSessionIndexStoreWithoutSetsKeepsParallelSignIns(t *testing.T) {
	f := newCredFixture(t)
	SetAuthSessionStore(slowStore{f.sessions})
	logoutAllEndsEvery(t, f, 32, nil)
}

// A session signed in before the upgrade is filed in the JSON list the index
// used to be; logout-all still ends it.
func TestSessionIndexRedisEndsSessionsFiledBeforeTheUpgrade(t *testing.T) {
	f := newCredFixture(t)
	mr := redisSessions(t)
	old, _ := f.login("u1")
	mr.Del("user_session_set:u1")
	if err := mr.Set("user_sessions:u1", ` + "`" + `["` + "`" + `+old+` + "`" + `"]` + "`" + `); err != nil {
		t.Fatal(err)
	}
	fresh, _ := f.login("u1")
	if rec := f.do(http.MethodPost, "/auth/logout-all", "{}", cookieHeader(fresh)); rec.Code != http.StatusOK {
		t.Fatalf("logout-all: %d %s", rec.Code, rec.Body.String())
	}
	for name, sid := range map[string]string{"filed before the upgrade": old, "fresh": fresh} {
		if rec := f.do(http.MethodGet, "/me", "", cookieHeader(sid)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("session %s after logout-all: %d", name, rec.Code)
		}
	}
}
`

// The audit of dealingi-back (2026-12): the per-user session index was a JSON
// list in one key, rewritten by read-modify-write. Two sign-ins at once each
// read the list and wrote it back with only their own id added; the id lost
// stayed out of reach of logout-all and of a password change.
func TestParallelSignInsAllEndWithLogoutAll(t *testing.T) {
	projectDir := buildSessionCredentialsProject(t)
	writeTestFile(t, filepath.Join(projectDir, "internal", "transport", "http", "cred_index_test.go"), sessionIndexTest)
	runGoOffline(t, projectDir, "github.com/example/credapp", "test", "-count=1", "-run", "TestSessionIndex", "./internal/transport/http/")
}
