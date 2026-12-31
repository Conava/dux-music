package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/reach"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Test builds a library that isn't stored and pings its server, for
// "Test connection" before adding. Nothing reaches the keyring or the index.
func (m *Manager) Test(ctx context.Context, kind string, config map[string]any, secrets map[string]string) (source.ServerInfo, error) {
	return m.test(ctx, kind, config, secrets, nil)
}

// TestLibrary is Test for an edit of the library: while the host stays, the
// server is reached as the library reaches it.
func (m *Manager) TestLibrary(ctx context.Context, id, kind string, config map[string]any, secrets map[string]string) (source.ServerInfo, error) {
	lib, err := m.library(ctx, id)
	if err != nil {
		return source.ServerInfo{}, err
	}
	was, _ := lib.Config["url"].(string)
	address, _ := config["url"].(string)
	if otherHost(was, address) || stepsDown(was, address) {
		return m.test(ctx, kind, config, secrets, nil)
	}
	keys := []string{source.SecretClientCert}
	for _, name := range source.ConfigStrings(lib.Config, source.ConfigHeaders) {
		keys = append(keys, source.SecretHeader(name))
	}
	for _, key := range keys {
		switch v, err := m.env.Secrets.Get(id, key); {
		case err == nil:
			secrets[key] = v
		case !errors.Is(err, source.ErrNoSecret):
			return source.ServerInfo{}, buildReason(err)
		}
	}
	accepted, _ := config[source.ConfigTrust].(map[string]any)
	stored := []string{source.ConfigTrust, source.ConfigClientCert, source.ConfigHeaders}
	// The second address belongs to the first as it stands.
	same := strings.TrimRight(was, "/") == strings.TrimRight(address, "/")
	if same {
		stored = append(stored, source.ConfigSecondURL)
	}
	for _, key := range stored {
		if v, ok := lib.Config[key]; ok {
			config[key] = v
		}
	}
	accept(config, accepted)
	var seed func(dir, test string)
	if dir := cmp.Or(m.env.StateDir, m.env.CacheDir); same && dir != "" {
		// What is known of the server and the network decides which address
		// may be used.
		seed = func(into, test string) {
			data, err := os.ReadFile(reach.StateFile(dir, id))
			if err == nil {
				err = atomicfile.WriteFile(reach.StateFile(into, test), data, 0o600)
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Infof("test server: %v", err)
			}
		}
	}
	return m.test(ctx, kind, config, secrets, seed)
}

func (m *Manager) test(ctx context.Context, kind string, config map[string]any, secrets map[string]string, seed func(dir, test string)) (source.ServerInfo, error) {
	src, done, err := m.buildUnstored(kind, config, secrets, seed)
	if err != nil {
		return source.ServerInfo{}, err
	}
	defer done()
	p, ok := src.(source.Pinger)
	if !ok {
		return source.ServerInfo{}, fmt.Errorf("a %s source has no server to test", kind)
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	info, err := p.Ping(pctx)
	if err != nil {
		log.Infof("test %s server: %v", kind, err)
		return info, failure(err)
	}
	return info, nil
}

// Accounts lists the accounts a session holds, for a library that isn't
// stored yet. config picks the account marked as current.
func (m *Manager) Accounts(ctx context.Context, kind string, config map[string]any, secrets map[string]string) ([]source.AccountChoice, error) {
	src, done, err := m.buildUnstored(kind, config, secrets, nil)
	if err != nil {
		return nil, err
	}
	defer done()
	p, ok := src.(source.AccountPicker)
	if !ok {
		return nil, Reason{Code: CodeNoAccounts, Message: fmt.Sprintf("a %s source has no accounts to choose from", kind)}
	}
	pctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	list, err := p.Accounts(pctx)
	if err != nil {
		log.Infof("list %s accounts: %v", kind, err)
		return nil, testFailure(err)
	}
	return list, nil
}

// buildUnstored builds a source that has no library behind it; done removes its scratch directory.
// seed puts state of an existing library into the scratch directory.
func (m *Manager) buildUnstored(kind string, config map[string]any, secrets map[string]string, seed func(dir, id string)) (source.Source, func(), error) {
	if _, ok := m.registry[kind]; !ok {
		return nil, nil, fmt.Errorf("unknown source kind %q (known: %s)", kind, strings.Join(m.Kinds(), ", "))
	}
	dir, err := os.MkdirTemp("", "dmusic-test-")
	if err != nil {
		return nil, nil, err
	}
	lib := source.Library{ID: "test-" + source.NewID(), Kind: kind, Name: "test", Enabled: true, Config: config}
	if seed != nil {
		seed(dir, lib.ID)
	}
	src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, secrets}, CacheDir: dir, Version: m.env.Version})
	if err != nil {
		_ = os.RemoveAll(dir)
		log.Infof("test %s server: %v", kind, err)
		return nil, nil, testFailure(err)
	}
	return src, func() { _ = src.Close(); _ = os.RemoveAll(dir) }, nil
}

// AddressProbe is what ProbeAddress learned, with the address that answered
// when the one given had no scheme.
type AddressProbe struct {
	source.ProbeResult
	URL string `json:"url,omitempty"`
}

// ProbeAddress checks a server address before any sign-in exists. The placeholder
// user only satisfies the factories; Probe never sends it.
// conn holds what reaching it takes.
func (m *Manager) ProbeAddress(ctx context.Context, kind, addr string, conn Connection) (AddressProbe, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" || strings.Contains(addr, "://") {
		res, err := m.probeAddress(ctx, kind, addr, conn)
		return AddressProbe{ProbeResult: res}, err
	}
	// Servers print their address without a scheme ("192.168.1.10:4533").
	secure, plain := "https://"+addr, "http://"+addr
	res, err := m.probeAddress(ctx, kind, secure, conn)
	if err == nil {
		return AddressProbe{ProbeResult: res, URL: secure}, nil
	}
	res2, err2 := m.probeAddress(ctx, kind, plain, conn)
	if err2 == nil || !reachedServer(err) && reachedServer(err2) {
		return AddressProbe{ProbeResult: res2, URL: plain}, err2
	}
	return AddressProbe{ProbeResult: res, URL: secure}, err
}

// reachedServer says whether a failed probe got an answer from a server, so
// its error says more than one that never connected.
func reachedServer(err error) bool {
	var r Reason
	return errors.As(err, &r) && r.Code != CodeServerUnreachable && r.Code != CodeTestFailed
}

func (m *Manager) probeAddress(ctx context.Context, kind, addr string, conn Connection) (source.ProbeResult, error) {
	if _, ok := m.registry[kind]; !ok {
		return source.ProbeResult{}, fmt.Errorf("unknown source kind %q (known: %s)", kind, strings.Join(m.Kinds(), ", "))
	}
	dir, err := os.MkdirTemp("", "dmusic-probe-")
	if err != nil {
		return source.ProbeResult{}, err
	}
	defer os.RemoveAll(dir)
	lib := source.Library{ID: "probe-" + source.NewID(), Kind: kind, Name: "probe", Enabled: true,
		Config: map[string]any{"url": addr, "username": "probe"}}
	secrets := map[string]string{"password": ""}
	if err := conn.Apply(lib.Config, secrets); err != nil {
		return source.ProbeResult{}, err
	}
	src, err := m.registry.Build(lib, source.Env{Secrets: overlay{nil, secrets}, CacheDir: dir, Version: m.env.Version})
	if err != nil {
		return source.ProbeResult{}, testFailure(err)
	}
	defer src.Close()
	p, ok := src.(source.Prober)
	if !ok {
		return source.ProbeResult{}, fmt.Errorf("a %s source has no server to check", kind)
	}
	res, err := p.Probe(ctx)
	if errors.Is(err, source.ErrNotRecognized) {
		return res, Reason{CodeNotRecognized, "That address isn't a server of this type"}
	}
	if err != nil {
		return res, failure(err)
	}
	return res, nil
}

// overlay serves the given secrets first and keeps writes in memory, so a
// trial build never touches the keyring.
type overlay struct {
	base source.Secrets
	vals map[string]string
}

func (o overlay) Get(lib, key string) (string, error) {
	if v, ok := o.vals[key]; ok {
		return v, nil
	}
	if o.base == nil {
		return "", fmt.Errorf("no %s given: %w", key, source.ErrNoSecret)
	}
	return o.base.Get(lib, key)
}

func (o overlay) Set(_, key, value string) error {
	if o.vals != nil {
		o.vals[key] = value
	}
	return nil
}

func (o overlay) Delete(string) error { return nil }
