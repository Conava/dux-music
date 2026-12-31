package keyring

import (
	"errors"
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
	"github.com/duxlabs-dev/dux-music/core/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type fakeService struct{ items map[string]string }

func key(a map[string]string) string { return a["library"] + "/" + a["key"] }

func (f *fakeService) get(a map[string]string) (string, bool, error) {
	v, ok := f.items[key(a)]
	return v, ok, nil
}

func (f *fakeService) set(_ string, a map[string]string, v string) error {
	f.items[key(a)] = v
	return nil
}

func (f *fakeService) delete(map[string]string) error { return nil }

// Without a keyring nothing is stored, and the bus isn't asked again on
// every call; one that starts later is picked up.
func TestMissingKeyring(t *testing.T) {
	var svc *fakeService
	dials := 0
	s := &Store{open: func() (backend, error) {
		dials++
		if svc == nil {
			return nil, errors.New("no bus")
		}
		return svc, nil
	}}
	require.ErrorIs(t, s.Set("lib", "password", "pw"), ErrUnavailable)
	_, err := s.Get("lib", "password")
	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, 1, dials)

	svc = &fakeService{items: map[string]string{}}
	s.failed = s.failed.Add(-retryAfter)
	require.NoError(t, s.Set("lib", "password", "pw"))
	got, err := s.Get("lib", "password")
	require.NoError(t, err)
	assert.Equal(t, "pw", got)
	assert.Equal(t, 2, dials)
}

// A bus that accepts and never answers must not hang the caller.
func TestSilentBusTimesOut(t *testing.T) {
	sock := filepath.Join(testenv.SocketDir(t), "bus")
	l, err := net.Listen("unix", sock)
	require.NoError(t, err)
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)
	old := connectTimeout
	connectTimeout = 200 * time.Millisecond
	defer func() { connectTimeout = old }()

	start := time.Now()
	_, err = openSecretService()
	require.Error(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
}

type attrFake struct {
	fakeService
	err error
}

func (f *attrFake) get(a map[string]string) (string, bool, error) {
	if f.err != nil {
		return "", false, f.err
	}
	v, ok := f.items["app:"+a["application"]]
	return v, ok, nil
}

func TestLookupReadsForeignSecrets(t *testing.T) {
	f := &attrFake{fakeService: fakeService{items: map[string]string{"app:chrome": "k"}}}
	s := &Store{open: func() (backend, error) { return f, nil }}

	v, ok, err := s.Lookup(map[string]string{"application": "chrome"})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "k", v)

	_, ok, err = s.Lookup(map[string]string{"application": "brave"})
	require.NoError(t, err)
	assert.False(t, ok)

	f.err = ErrLocked
	_, _, err = s.Lookup(map[string]string{"application": "chrome"})
	require.ErrorIs(t, err, ErrLocked)

	missing := &Store{open: func() (backend, error) { return nil, errors.New("no bus") }}
	_, _, err = missing.Lookup(nil)
	require.ErrorIs(t, err, ErrUnavailable)
}

// attrStore matches like the Secret Service: an item answers a query when it
// carries every queried attribute.
type attrStore struct {
	items   []map[string]string
	values  []string
	failSet bool
}

func (f *attrStore) find(q map[string]string) []int {
	var hit []int
next:
	for i, it := range f.items {
		for k, v := range q {
			if it[k] != v {
				continue next
			}
		}
		hit = append(hit, i)
	}
	return hit
}

func (f *attrStore) get(q map[string]string) (string, bool, error) {
	if h := f.find(q); len(h) > 0 {
		return f.values[h[0]], true, nil
	}
	return "", false, nil
}

func (f *attrStore) set(_ string, a map[string]string, v string) error {
	if f.failSet {
		return errors.New("locked")
	}
	f.items, f.values = append(f.items, a), append(f.values, v)
	return nil
}

func (f *attrStore) delete(q map[string]string) error {
	for _, i := range slices.Backward(f.find(q)) {
		f.items = slices.Delete(f.items, i, i+1)
		f.values = slices.Delete(f.values, i, i+1)
	}
	return nil
}

func storeWith(f *attrStore) *Store { return &Store{b: f} }

func TestEntriesUnderAnOldName(t *testing.T) {
	for _, app := range []string{"io.github.conava.DuxMusic", "io.github.conava.DuxPlayer"} { // legacy names
		t.Run(app, func(t *testing.T) {
			s := testenv.NewSteps(t)
			old := func(library, key string) map[string]string { return attrsFor(app, library, key) }
			entry := func(f *attrStore, attrs map[string]string, value string) {
				require.NoError(s, f.set("", attrs, value))
			}

			s.Step("an old entry moves to the new name")
			f := &attrStore{}
			entry(f, old("lib", "password"), "pw")
			got, err := storeWith(f).Get("lib", "password")
			require.NoError(s, err)
			assert.Equal(s, "pw", got)
			require.Len(s, f.items, 1)
			assert.Equal(s, attrs("lib", "password"), f.items[0])

			s.Step("it stays when the new one can't be stored")
			f = &attrStore{}
			entry(f, old("lib", "password"), "pw")
			f.failSet = true
			got, err = storeWith(f).Get("lib", "password")
			require.NoError(s, err)
			assert.Equal(s, "pw", got)
			require.Len(s, f.items, 1)
			assert.Equal(s, app, f.items[0]["application"])

			s.Step("the new entry wins")
			f = &attrStore{}
			entry(f, old("lib", "password"), "old")
			entry(f, attrs("lib", "password"), "new")
			got, err = storeWith(f).Get("lib", "password")
			require.NoError(s, err)
			assert.Equal(s, "new", got)
			assert.Len(s, f.items, 2)

			s.Step("no entry at all is named as such")
			_, err = storeWith(&attrStore{}).Get("lib", "password")
			require.ErrorIs(s, err, source.ErrNoSecret)

			s.Step("removing takes the old entries too")
			f = &attrStore{}
			for _, a := range []map[string]string{old("lib", "password"), old("lib", "token"), attrs("lib", "token"), old("other", "password")} {
				entry(f, a, "v")
			}
			require.NoError(s, storeWith(f).DeleteKey("lib", "token"))
			require.Len(s, f.items, 2)
			require.NoError(s, storeWith(f).Delete("lib"))
			require.Len(s, f.items, 1)
			assert.Equal(s, "other", f.items[0]["library"])
		})
	}
}

func TestCheckSaysWhetherLoginsCanBeRemoved(t *testing.T) {
	for name, c := range map[string]struct {
		open func() (backend, error)
		want error
	}{
		"answers":    {func() (backend, error) { return &fakeService{items: map[string]string{}}, nil }, nil},
		"locked":     {func() (backend, error) { return lockedService{}, nil }, ErrLocked},
		"no service": {func() (backend, error) { return nil, errors.New("nothing on the bus") }, ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, (&Store{open: c.open}).Check(), c.want)
		})
	}
}

type lockedService struct{ backend }

func (lockedService) get(map[string]string) (string, bool, error) { return "", false, ErrLocked }
