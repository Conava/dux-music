package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/duxlabs-dev/dux-music/core/internal/player/engine"
	"github.com/duxlabs-dev/dux-music/core/internal/remux"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// Loaded is a TopicLoaded event about the playing track's stream. Whole says
// the player holds all of its audio, so CopyLoaded can write it to a file.
// Otherwise nothing more loads by itself: the user skipped past a part, the
// track is larger than the player's cache, or the backend keeps no audio.
type Loaded struct {
	Track source.Track
	Whole bool
}

type toldLoaded struct {
	proc  *process
	entry int64
	whole bool
}

const (
	// dumpLog is the log prefix of mpv's dump-cache. It warns on every use, and
	// goes on after a failed write as if nothing was wrong.
	dumpLog = "recorder"
	// dumpTimeout bounds writing the loaded audio to a file.
	dumpTimeout = time.Minute
	// loadedEvery is the time between two looks at whether mpv still loads.
	loadedEvery = time.Second
	// A library's durations are often whole seconds and rounded, those of a
	// container are exact up to its last packet.
	libraryLengthSlack = 2.0
	fileLengthSlack    = 0.5
)

var errNotLoaded = errors.New("the player hasn't loaded the whole track")

// dumpTypes are the file types mpv writes a stream's packets to unchanged, by
// its name for the stream's format.
var dumpTypes = map[string]string{
	"mp3": ".mp3", "flac": ".flac", "ogg": ".ogg", "wav": ".wav", "aiff": ".aiff", "aac": ".aac",
	"mov,mp4,m4a,3gp,3g2,mj2": ".m4a", "mkv": ".webm", "matroska,webm": ".webm",
}

// cacheState is what mpv says about the audio it has loaded.
type cacheState struct {
	Ranges []struct {
		Start float64 `json:"start"`
		End   float64 `json:"end"`
	} `json:"seekable-ranges"`
	BOF bool `json:"bof-cached"`
	EOF bool `json:"eof-cached"`
	// Done says the stream was read to its end.
	Done bool `json:"eof"`
}

// whole says the loaded audio runs from the first to the last packet without a
// hole. A connection that broke off also ends the stream, so the end has to be
// where the file (length) and the library (want, 0 for unknown) put it. sized
// says the server told the file's size, which length then follows from.
func (s cacheState) whole(length, want float64, sized bool) bool {
	if !s.BOF || !s.EOF || len(s.Ranges) != 1 || length <= 0 || want <= 0 && !sized {
		return false
	}
	end := s.Ranges[0].End
	return s.Ranges[0].Start < fileLengthSlack && end >= length-fileLengthSlack && end >= want-libraryLengthSlack
}

// loadedAudio is the playing file as mpv has loaded it.
type loadedAudio struct {
	cacheState
	length float64
	whole  bool
}

// end is where the audio of a whole track ends. mpv estimates the length of
// some formats, such as AAC, and may not have corrected it yet.
func (a loadedAudio) end() float64 { return max(a.length, a.Ranges[0].End) }

// playingStream is the current item while it plays from a stream.
func (p *Player) playingStream() (Item, bool) {
	it, ok := p.queue.Current()
	st, open := p.streams[it.UID]
	return it, ok && open && st.Copy == nil && p.active && p.loaded && p.remote == nil && p.proc != nil && !filepath.IsAbs(st.URL)
}

func (p *Player) loadedAudio(ctx context.Context, it Item) (loadedAudio, error) {
	var a loadedAudio
	data, err := p.cmd(ctx, "get_property", "demuxer-cache-state")
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(data, &a.cacheState); err != nil {
		return a, fmt.Errorf("read mpv's cache state: %w", err)
	}
	number := func(name string) (n float64) {
		if data, err := p.cmd(ctx, "get_property", name); err == nil {
			_ = json.Unmarshal(data, &n)
		}
		return n
	}
	a.length = number("duration")
	a.whole = a.cacheState.whole(a.length, it.Track.Duration, number("file-size") > 0)
	return a, nil
}

// checkLoaded publishes a Loaded when the playing stream is whole, or when it
// won't be. settled says the backend stopped loading, also short of the end.
func (p *Player) checkLoaded(ctx context.Context, settled bool) {
	it, ok := p.playingStream()
	told := toldLoaded{proc: p.proc, entry: p.curEntry}
	if !ok || p.toldLoaded == (toldLoaded{proc: p.proc, entry: p.curEntry, whole: true}) {
		return
	}
	if !p.builtin() {
		a, err := p.loadedAudio(ctx, it)
		if err != nil {
			log.Debugf("loaded audio of %q: %v", it.Track.Title, err)
			return
		}
		told.whole = a.whole
		settled = settled || a.Done
	}
	if told == p.toldLoaded || !told.whole && !settled {
		return
	}
	p.toldLoaded = told
	p.cfg.Publish(TopicLoaded, Loaded{Track: it.Track, Whole: told.whole})
}

// watchLoaded looks at the stream again in a while. mpv reports that it stopped
// loading only if it was seen loading, so a quick load passes unnoticed.
func (p *Player) watchLoaded() {
	_, ok := p.playingStream()
	if ok && !p.builtin() && p.toldLoaded != (toldLoaded{proc: p.proc, entry: p.curEntry, whole: true}) {
		p.loadedTick = time.After(loadedEvery)
	}
}

func (p *Player) stepLoaded(ctx context.Context) {
	if _, ok := p.playingStream(); !ok {
		return
	}
	var idle bool
	if data, err := p.cmd(ctx, "get_property", "demuxer-cache-idle"); err == nil {
		_ = json.Unmarshal(data, &idle)
	}
	if !idle {
		p.watchLoaded()
		return
	}
	p.checkLoaded(ctx, true)
}

// CopyLoaded writes the audio of the playing track, once a Loaded said it is
// whole, to a file named base plus an extension, and returns its path. It
// downloads nothing and playback goes on. A copy that isn't complete is an
// error and leaves no file.
func (p *Player) CopyLoaded(ctx context.Context, ref source.Ref, base string) (string, error) {
	var a loadedAudio
	var c *conn
	var entry int64
	var path string
	err := p.do(ctx, func(ctx context.Context) error {
		it, ok := p.playingStream()
		if !ok || it.Track.Ref() != ref || p.builtin() {
			return errNotLoaded
		}
		var err error
		if a, err = p.loadedAudio(ctx, it); err != nil {
			return err
		}
		if !a.whole {
			return errNotLoaded
		}
		data, err := p.cmd(ctx, "get_property", "file-format")
		if err != nil {
			return err
		}
		var format string
		_ = json.Unmarshal(data, &format)
		ext := dumpTypes[format]
		if ext == "" {
			return fmt.Errorf("can't write the stream's format %q to a file", format)
		}
		c, entry, path = p.proc.conn, p.curEntry, base+ext
		return nil
	})
	if err != nil {
		return "", err
	}
	// Not cut off by ctx: mpv would still create the file, after its removal.
	_, err = c.commandAsync(context.WithoutCancel(ctx), dumpTimeout, "dump-cache", 0, a.end()+fileLengthSlack, path)
	if err == nil {
		// mpv may have moved on to the next file before it got to the command.
		err = p.do(ctx, func(context.Context) error {
			if p.proc == nil || p.proc.conn != c || p.curEntry != entry || p.endedInto != 0 {
				return errors.New("the track changed while it was copied")
			}
			return nil
		})
	}
	if err == nil {
		err = finishCopy(ctx, path, a)
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// finishCopy checks that the file at path holds all the audio of a.
func finishCopy(ctx context.Context, path string, a loadedAudio) error {
	length, err := engine.Length(ctx, path)
	if err != nil {
		return fmt.Errorf("check the copy: %w", err)
	}
	if length.Seconds() < a.end()-fileLengthSlack {
		return fmt.Errorf("the copy holds %.1f of %.1f seconds", length.Seconds(), a.end())
	}
	if !strings.HasSuffix(path, ".m4a") {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	last := time.Duration(a.Ranges[0].End * float64(time.Second))
	if err := remux.RestorePriming(f, last, time.Duration(a.length*float64(time.Second))); err != nil {
		log.Debugf("the copy keeps its encoder's delay: %v", err)
	}
	return nil
}
