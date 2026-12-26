package testenv

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	secretsName      = "org.freedesktop.secrets"
	secretsPath      = dbus.ObjectPath("/org/freedesktop/secrets")
	secretCollection = dbus.ObjectPath("/org/freedesktop/secrets/collection/login")
	secretSession    = dbus.ObjectPath("/org/freedesktop/secrets/session/s")
)

type secretValue struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type secretItem struct {
	attrs map[string]string
	value []byte
}

// Secrets is a Secret Service on a private bus, kept in memory and unlocked.
type Secrets struct {
	conn  *dbus.Conn
	mu    sync.Mutex
	items map[dbus.ObjectPath]secretItem
	next  int
}

// Values are the stored secrets, sorted.
func (s *Secrets) Values() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, item := range s.items {
		out = append(out, string(item.value))
	}
	slices.Sort(out)
	return out
}

// FakeSecrets serves the Secret Service on the bus at addr until the test ends.
func FakeSecrets(t testing.TB, addr string) *Secrets {
	t.Helper()
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := &Secrets{conn: conn, items: map[dbus.ObjectPath]secretItem{}}
	export := func(v any, path dbus.ObjectPath, iface string) {
		if err := conn.Export(v, path, "org.freedesktop.Secret."+iface); err != nil {
			t.Fatal(err)
		}
	}
	export(secretService{s}, secretsPath, "Service")
	export(secretStore{s}, secretCollection, "Collection")
	export(secretSessionObject{}, secretSession, "Session")
	for path, props := range map[dbus.ObjectPath]prop.Map{
		secretsPath: {"org.freedesktop.Secret.Service": {
			"Collections": {Value: []dbus.ObjectPath{secretCollection}},
		}},
		secretCollection: {"org.freedesktop.Secret.Collection": {"Locked": {Value: false}}},
	} {
		if _, err := prop.Export(conn, path, props); err != nil {
			t.Fatal(err)
		}
	}
	reply, err := conn.RequestName(secretsName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("can't own %s: %v %v", secretsName, reply, err)
	}
	return s
}

type secretService struct{ s *Secrets }

func (v secretService) OpenSession(string, dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
	return dbus.MakeVariant(""), secretSession, nil
}

func (v secretService) SearchItems(attrs map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	found := []dbus.ObjectPath{}
	for path, item := range v.s.items {
		all := true
		for k, want := range attrs {
			all = all && item.attrs[k] == want
		}
		if all {
			found = append(found, path)
		}
	}
	slices.Sort(found)
	return found, []dbus.ObjectPath{}, nil
}

func (v secretService) Unlock(paths []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	return paths, "/", nil
}

func (v secretService) ReadAlias(string) (dbus.ObjectPath, *dbus.Error) { return secretCollection, nil }

type secretStore struct{ s *Secrets }

func (v secretStore) CreateItem(props map[string]dbus.Variant, secret secretValue, _ bool) (dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
	var attrs map[string]string
	for name, value := range props {
		if strings.HasSuffix(name, ".Attributes") {
			if err := value.Store(&attrs); err != nil {
				return "", "", dbus.MakeFailedError(err)
			}
		}
	}
	s := v.s
	s.mu.Lock()
	var path dbus.ObjectPath
	for p, item := range s.items {
		if maps.Equal(item.attrs, attrs) {
			path = p
		}
	}
	fresh := path == ""
	if fresh {
		s.next++
		path = dbus.ObjectPath(fmt.Sprintf("%s/%d", secretCollection, s.next))
	}
	s.items[path] = secretItem{attrs: attrs, value: secret.Value}
	s.mu.Unlock()
	if fresh {
		if err := s.conn.Export(secretEntry{s, path}, path, "org.freedesktop.Secret.Item"); err != nil {
			return "", "", dbus.MakeFailedError(err)
		}
	}
	return path, "/", nil
}

type secretEntry struct {
	s    *Secrets
	path dbus.ObjectPath
}

func (e secretEntry) GetSecret(session dbus.ObjectPath) (secretValue, *dbus.Error) {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	return secretValue{Session: session, Parameters: []byte{}, Value: e.s.items[e.path].value, ContentType: "text/plain"}, nil
}

func (e secretEntry) Delete() (dbus.ObjectPath, *dbus.Error) {
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	delete(e.s.items, e.path)
	return "/", nil
}

type secretSessionObject struct{}

func (secretSessionObject) Close() *dbus.Error { return nil }
