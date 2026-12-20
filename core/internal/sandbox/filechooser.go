package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/portal"
	"github.com/godbus/dbus/v5"
)

const (
	desktopBus           = "org.freedesktop.portal.Desktop"
	desktopPath          = "/org/freedesktop/portal/desktop"
	fileChooserInterface = "org.freedesktop.portal.FileChooser"
	requestInterface     = "org.freedesktop.portal.Request"
)

// PickTimeout bounds a file dialog the user leaves open.
const PickTimeout = 30 * time.Minute

// PickFolder asks the user for a folder through the portal's FileChooser and
// returns the path the app can open: below the document portal, or the real
// path when the folder is already shared with the app. Errors are
// portal.ErrCancelled, portal.ErrNoPortal or the cause.
func PickFolder(ctx context.Context, conn *dbus.Conn, title, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, PickTimeout)
	defer cancel()
	options := map[string]dbus.Variant{
		"directory": dbus.MakeVariant(true),
		"multiple":  dbus.MakeVariant(false),
	}
	if dir != "" {
		// The portal wants a NUL-terminated byte string here.
		options["current_folder"] = dbus.MakeVariant(append([]byte(dir), 0))
	}
	uris, err := openFile(ctx, conn, title, options)
	if err != nil {
		return "", err
	}
	if path, ok := firstLocalPath(uris); ok {
		return path, nil
	}
	return "", errors.New("portal: the file chooser returned no local folder")
}

// PickFile asks the user for a file like PickFolder. patterns are glob
// patterns such as "*.json" the dialog offers as one filter; an empty or
// unusable list shows all files.
func PickFile(ctx context.Context, conn *dbus.Conn, title string, patterns []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, PickTimeout)
	defer cancel()
	options := map[string]dbus.Variant{"multiple": dbus.MakeVariant(false)}
	if filters, ok := fileFilters(patterns); ok {
		options["filters"] = filters
	}
	uris, err := openFile(ctx, conn, title, options)
	if err != nil {
		return "", err
	}
	if path, ok := firstLocalPath(uris); ok {
		return path, nil
	}
	return "", errors.New("portal: the file chooser returned no local file")
}

const (
	maxFilters   = 16
	maxFilterLen = 64
)

// filterRule and fileFilter are the portal's a(sa(us)) filters; kind 0 is a
// glob pattern.
type filterRule struct {
	Kind    uint32
	Pattern string
}

type fileFilter struct {
	Name  string
	Rules []filterRule
}

func fileFilters(patterns []string) (dbus.Variant, bool) {
	if len(patterns) == 0 || len(patterns) > maxFilters {
		return dbus.Variant{}, false
	}
	rules := make([]filterRule, 0, len(patterns))
	for _, p := range patterns {
		if p == "" || len(p) > maxFilterLen || !printable(p) {
			return dbus.Variant{}, false
		}
		rules = append(rules, filterRule{Pattern: p})
	}
	return dbus.MakeVariant([]fileFilter{{Name: strings.Join(patterns, ", "), Rules: rules}}), true
}

func firstLocalPath(uris []string) (string, bool) {
	for _, raw := range uris {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "file" || u.Path == "" || u.Host != "" && u.Host != "localhost" {
			continue
		}
		return u.Path, true
	}
	return "", false
}

func openFile(ctx context.Context, conn *dbus.Conn, title string, options map[string]dbus.Variant) ([]string, error) {
	token := newHandleToken()
	options["handle_token"] = dbus.MakeVariant(token)
	waiter, err := newResponseWaiter(conn, requestPath(conn, token))
	if err != nil {
		return nil, err
	}
	defer waiter.close()

	var handle dbus.ObjectPath
	call := conn.Object(desktopBus, desktopPath).CallWithContext(ctx, fileChooserInterface+".OpenFile", 0, "", title, options)
	if err := call.Store(&handle); err != nil {
		// A canceled call may still have opened the dialog.
		if ctx.Err() != nil {
			waiter.closeRequest()
		}
		return nil, callFailure(ctx, err)
	}
	if err := waiter.redirect(handle); err != nil {
		return nil, err
	}
	results, err := waiter.wait(ctx)
	if err != nil {
		return nil, err
	}
	uris, _ := results["uris"].Value().([]string)
	return uris, nil
}

func callFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch errorName(err) {
	case "org.freedesktop.DBus.Error.ServiceUnknown",
		"org.freedesktop.DBus.Error.NameHasNoOwner",
		"org.freedesktop.DBus.Error.UnknownMethod",
		"org.freedesktop.DBus.Error.UnknownInterface",
		"org.freedesktop.DBus.Error.UnknownObject":
		return portal.ErrNoPortal
	}
	return fmt.Errorf("portal file chooser: %w", err)
}

// godbus returns both dbus.Error and *dbus.Error.
func errorName(err error) string {
	var value dbus.Error
	if errors.As(err, &value) {
		return value.Name
	}
	var ptr *dbus.Error
	if errors.As(err, &ptr) {
		return ptr.Name
	}
	return ""
}

func newHandleToken() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "dmusic" + hex.EncodeToString(b[:])
}

// requestPath predicts the Request object path the portal creates for a call
// carrying the given handle_token.
func requestPath(conn *dbus.Conn, token string) dbus.ObjectPath {
	sender := strings.ReplaceAll(strings.TrimPrefix(conn.Names()[0], ":"), ".", "_")
	return dbus.ObjectPath(desktopPath + "/request/" + sender + "/" + token)
}

// responseWaiter subscribes to a Request's Response signal before the
// portal method is called, closing the race between call and signal.
type responseWaiter struct {
	conn    *dbus.Conn
	path    dbus.ObjectPath
	signals chan *dbus.Signal
}

func newResponseWaiter(conn *dbus.Conn, path dbus.ObjectPath) (*responseWaiter, error) {
	if err := conn.AddMatchSignal(matchResponse(path)...); err != nil {
		return nil, fmt.Errorf("subscribe portal response: %w", err)
	}
	w := &responseWaiter{conn: conn, path: path, signals: make(chan *dbus.Signal, 4)}
	conn.Signal(w.signals)
	return w, nil
}

func matchResponse(path dbus.ObjectPath) []dbus.MatchOption {
	return []dbus.MatchOption{
		dbus.WithMatchInterface(requestInterface),
		dbus.WithMatchMember("Response"),
		dbus.WithMatchObjectPath(path),
	}
}

// redirect follows the handle the portal returned when it differs from the
// predicted path (portal backends before 0.9).
func (w *responseWaiter) redirect(path dbus.ObjectPath) error {
	if path == w.path {
		return nil
	}
	if err := w.conn.AddMatchSignal(matchResponse(path)...); err != nil {
		return fmt.Errorf("subscribe portal response: %w", err)
	}
	_ = w.conn.RemoveMatchSignal(matchResponse(w.path)...)
	w.path = path
	return nil
}

func (w *responseWaiter) wait(ctx context.Context) (map[string]dbus.Variant, error) {
	for {
		select {
		case sig, ok := <-w.signals:
			// godbus closes the channel when the connection drops.
			if !ok {
				return nil, dbus.ErrClosed
			}
			if sig.Path != w.path || sig.Name != requestInterface+".Response" || len(sig.Body) < 2 {
				continue
			}
			code, ok := sig.Body[0].(uint32)
			if !ok {
				return nil, errors.New("malformed portal response")
			}
			results, _ := sig.Body[1].(map[string]dbus.Variant)
			switch code {
			case 0:
				return results, nil
			case 1:
				return nil, portal.ErrCancelled
			default:
				return nil, fmt.Errorf("portal request failed (code %d)", code)
			}
		case <-ctx.Done():
			w.closeRequest()
			return nil, ctx.Err()
		}
	}
}

// closeRequest dismisses the dialog of a caller that gave up.
func (w *responseWaiter) closeRequest() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = w.conn.Object(desktopBus, w.path).CallWithContext(ctx, requestInterface+".Close", 0).Err
}

func (w *responseWaiter) close() {
	_ = w.conn.RemoveMatchSignal(matchResponse(w.path)...)
	w.conn.RemoveSignal(w.signals)
}
