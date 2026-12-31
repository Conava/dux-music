package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

const (
	// MaxFileBytes caps a downloaded track.
	MaxFileBytes = 2 << 30
	// StallTimeout ends a download that receives nothing for so long.
	StallTimeout    = 30 * time.Second
	downloadTimeout = 30 * time.Minute
)

var (
	// ErrBroken marks a download the connection broke off, or a server that
	// can't serve it now.
	ErrBroken  = errors.New("the download broke off")
	ErrStalled = errors.New("the server stopped sending the file")
)

// Again runs fetch once more if the connection broke under it or the server
// went silent: the second try gets a new connection.
func Again(ctx context.Context, fetch func() error) error {
	err := fetch()
	if ctx.Err() == nil && (errors.Is(err, source.ErrNoConnection) || errors.Is(err, ErrStalled)) {
		err = fetch()
	}
	return err
}

// Body is the file of a download on its way. Its read errors are ErrBroken.
type Body struct {
	// Length is what the server says the file has, -1 when it doesn't.
	Length int64

	ctx     context.Context
	body    io.ReadCloser
	head    []byte
	headErr error
	timer   *time.Timer
	stall   time.Duration
	cancel  func()
}

// Open asks for the file at streamURL, with a total timeout and a stall
// timeout. Stream URLs carry credentials, so no error holds one.
func Open(ctx context.Context, client *http.Client, streamURL string, stall time.Duration) (*Body, error) {
	ctx, cancelTotal := context.WithTimeout(ctx, downloadTimeout)
	ctx, stalled := context.WithCancelCause(ctx)
	b := &Body{ctx: ctx, stall: stall, timer: time.AfterFunc(stall, func() { stalled(ErrStalled) })}
	b.cancel = func() {
		b.timer.Stop()
		stalled(nil)
		cancelTotal()
	}
	resp, err := b.get(client, streamURL)
	if err != nil {
		b.cancel()
		return nil, err
	}
	b.body, b.Length = resp.Body, resp.ContentLength
	if err := b.sniff(resp); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

// sniff reads the start of the reply, which the caller then reads again, and
// refuses one that is no media. An error reading it is left for that read.
func (b *Body) sniff(resp *http.Response) error {
	head := make([]byte, source.SniffLen)
	n, err := 0, error(nil)
	for n < len(head) && err == nil {
		var m int
		m, err = b.Read(head[n:])
		n += m
	}
	// A reply that broke off is not judged.
	if (err == nil || err == io.EOF) && source.NoMedia(resp.Header.Get("Content-Type"), head[:n]) {
		rest, _ := io.ReadAll(io.LimitReader(b, int64(maxReply-n)))
		return fmt.Errorf("%w: %w", ErrBroken, &reply{code: resp.StatusCode, status: resp.Status, body: append(head[:n], rest...)})
	}
	b.head, b.headErr = head[:n], err
	return nil
}

func (b *Body) get(client *http.Client, streamURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(b.ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return nil, errors.New("the stream address is not a URL")
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, errors.New("only streams over http(s) are downloaded")
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, b.broken(err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	said, _ := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	resp.Body.Close()
	err = &reply{code: resp.StatusCode, status: resp.Status, body: said}
	if resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable {
		return nil, fmt.Errorf("%w: %w", ErrBroken, err)
	}
	return nil, err
}

func (b *Body) broken(err error) error {
	if errors.Is(context.Cause(b.ctx), ErrStalled) {
		err = ErrStalled
	}
	return fmt.Errorf("%w: %w", ErrBroken, err)
}

// Read moves the stall deadline on whenever it brings data.
func (b *Body) Read(p []byte) (int, error) {
	if len(b.head) > 0 {
		n := copy(p, b.head)
		b.head = b.head[n:]
		return n, nil
	}
	if b.headErr != nil {
		return 0, b.headErr
	}
	n, err := b.body.Read(p)
	if n > 0 {
		b.timer.Reset(b.stall)
	}
	if err != nil && err != io.EOF {
		err = b.broken(err)
	}
	return n, err
}

// Close ends the download.
func (b *Body) Close() error {
	defer b.cancel()
	return b.body.Close()
}
