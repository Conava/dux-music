package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-music/core/internal/reach"
	"github.com/Conava/dux-music/core/internal/source"
)

// ConnectionChange changes how a server library is reached; what is nil stays
// as it is.
type ConnectionChange struct {
	// SecondAddress is the server's other address, "" for none.
	SecondAddress *string
	// Accept is a certificate to accept, or to forget with an empty
	// fingerprint.
	Accept *source.Certificate
	// ClientCert is the path of a PKCS #12 file, "" for none.
	ClientCert         *string
	ClientCertPassword *string
	// Header names an extra request header; HeaderValue "" removes it.
	Header      string
	HeaderValue string
}

var errNoServer = errors.New("only a server library has connection settings")

// SetConnection applies a change and reaches the server anew. A change that
// can't be used changes nothing.
func (m *Manager) SetConnection(ctx context.Context, id string, change ConnectionChange) error {
	m.await(ctx, id)
	lib, err := m.library(ctx, id)
	if err != nil {
		return err
	}
	if src, err := m.get(id); err == nil {
		if _, ok := src.(source.Connected); !ok {
			return errNoServer
		}
	}
	if address, _ := lib.Config["url"].(string); address == "" {
		return errNoServer
	}
	config, secrets, drop, err := connectionConfig(lib.Config, change)
	if err != nil {
		return err
	}
	lib.Config = maps.Clone(lib.Config)
	applyConfig(lib.Config, config)
	// Built with the new values first, so a bad edit changes nothing.
	trial, err := m.registry.Build(lib, source.Env{Secrets: overlay{m.env.Secrets, maps.Clone(secrets)}, CacheDir: m.env.CacheDir,
		StateDir: m.env.StateDir, Version: m.env.Version})
	if err != nil {
		log.Infof("library %s: connection settings: %v", lib.Name, err)
		return failure(err)
	}
	_ = trial.Close()
	for k, v := range secrets {
		if err := m.env.Secrets.Set(id, k, v); err != nil {
			return fmt.Errorf("store the secret: %w", err)
		}
	}
	lib, err = m.editConfig(ctx, id, config)
	if err != nil {
		return err
	}
	m.dropKeys(id, drop...)
	m.build(lib)
	m.check(ctx, lib)
	m.mu.RLock()
	src := m.sources[id]
	m.mu.RUnlock()
	if c, ok := src.(source.Connected); ok {
		c.CheckAddresses(ctx)
	}
	m.changes.Add(1)
	m.PublishChanges(ctx)
	return nil
}

// connectionConfig turns a change into config keys, secrets to store and
// secret keys to remove.
func connectionConfig(current map[string]any, change ConnectionChange) (config map[string]any, secrets map[string]string, drop []string, err error) {
	config, secrets = map[string]any{}, map[string]string{}
	if change.SecondAddress != nil {
		address := strings.TrimRight(strings.TrimSpace(*change.SecondAddress), "/")
		if address != "" && !strings.Contains(address, "://") {
			address = "https://" + address
		}
		switch first, _ := current["url"].(string); {
		case address == "":
			config[source.ConfigSecondURL] = nil
		case address == strings.TrimRight(first, "/"):
			return nil, nil, nil, Reason{CodeBadAddress, "That is the first address"}
		default:
			if _, err := source.ServerURL(address); err != nil {
				return nil, nil, nil, testFailure(err)
			}
			config[source.ConfigSecondURL] = address
		}
	}
	if c := change.Accept; c != nil {
		trust := map[string]any{}
		if old, ok := current[source.ConfigTrust].(map[string]any); ok {
			maps.Copy(trust, old)
		}
		switch print := reach.Fingerprint(c.Fingerprint); {
		case c.Fingerprint == "":
			delete(trust, c.Address)
		case print == "":
			return nil, nil, nil, errors.New("a fingerprint is 64 hex digits (SHA-256)")
		default:
			trust[c.Address] = print
		}
		config[source.ConfigTrust] = trust
		if len(trust) == 0 {
			config[source.ConfigTrust] = nil
		}
	}
	if change.ClientCert != nil {
		path := strings.TrimSpace(*change.ClientCert)
		if rest, ok := strings.CutPrefix(path, "~/"); ok {
			home, _ := os.UserHomeDir()
			path = filepath.Join(home, rest)
		}
		if path == "" {
			config[source.ConfigClientCert] = nil
			drop = append(drop, source.SecretClientCert)
		} else {
			if !filepath.IsAbs(path) {
				return nil, nil, nil, Reason{CodeClientCertificate, "Give the certificate file's full path"}
			}
			config[source.ConfigClientCert] = path
		}
	}
	if change.ClientCertPassword != nil {
		secrets[source.SecretClientCert] = *change.ClientCertPassword
	}
	if change.Header != "" {
		names := slices.DeleteFunc(slices.Clone(source.ConfigStrings(current, source.ConfigHeaders)), func(n string) bool {
			return strings.EqualFold(n, change.Header)
		})
		if change.HeaderValue == "" {
			for _, n := range source.ConfigStrings(current, source.ConfigHeaders) {
				if strings.EqualFold(n, change.Header) {
					drop = append(drop, source.SecretHeader(n))
				}
			}
		} else {
			if reach.CheckHeader(change.Header, change.HeaderValue) != nil || len(names) >= reach.MaxHeaders {
				return nil, nil, nil, Reason{CodeBadHeader, "That header can't be added"}
			}
			names = append(names, change.Header)
			secrets[source.SecretHeader(change.Header)] = change.HeaderValue
		}
		list := make([]any, len(names))
		for i, n := range names {
			list[i] = n
		}
		config[source.ConfigHeaders] = list
		if len(list) == 0 {
			config[source.ConfigHeaders] = nil
		}
	}
	return config, secrets, drop, nil
}

// accept adds accepted certificates to a config.
func accept(config map[string]any, accepted map[string]any) {
	if len(accepted) == 0 {
		return
	}
	trust := map[string]any{}
	if old, ok := config[source.ConfigTrust].(map[string]any); ok {
		maps.Copy(trust, old)
	}
	maps.Copy(trust, accepted)
	config[source.ConfigTrust] = trust
}

func (m *Manager) dropKeys(id string, keys ...string) {
	kd, ok := m.env.Secrets.(source.KeyDeleter)
	if !ok {
		return
	}
	for _, k := range keys {
		if err := kd.DeleteKey(id, k); err != nil {
			log.Warnf("library %s: can't remove a stored secret: %v", id, err)
		}
	}
}

// leaveServer drops what belongs to the server a library moves away from: its
// other address, accepted certificates and headers. It returns the secret keys
// to remove.
func leaveServer(config map[string]any) (drop []string) {
	for _, n := range source.ConfigStrings(config, source.ConfigHeaders) {
		drop = append(drop, source.SecretHeader(n))
	}
	delete(config, source.ConfigHeaders)
	delete(config, source.ConfigSecondURL)
	delete(config, source.ConfigTrust)
	return drop
}
