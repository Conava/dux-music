package artists

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-music/core/internal/atomicfile"
	"github.com/duxlabs-dev/dux-music/core/internal/lifecycle"
	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// How long an online answer is kept: found, and not found.
const (
	foundTTL    = 30 * 24 * time.Hour
	notFoundTTL = 7 * 24 * time.Hour
	callTimeout = 10 * time.Second
	maxJSON     = 2 << 20
	// lookups bounds the online lookups running at once.
	lookups = 2
	// musicBrainzGap is MusicBrainz' rate limit: one request per second.
	musicBrainzGap = time.Second
	// A busy answer that names a time is left alone that long, at least mbFloor,
	// growing by half with each in a row up to mbGrownMax: MusicBrainz sheds
	// load at random and names a second.
	mbFloor    = 2 * time.Second
	mbGrownMax = 30 * time.Second
	// Without a named time the wait doubles with each busy answer in a row.
	mbBackoff = 10 * time.Second
	// mbBackoffMax bounds every wait, also a named one.
	mbBackoffMax = 5 * time.Minute
	// mbYield is how often a background request looks again while another goes first.
	mbYield = 100 * time.Millisecond
)

// Endpoints are the services' base URLs; tests point them at a fake.
type Endpoints struct {
	MusicBrainz string
	Wikidata    string
	// Wikipedia gets the language code ("en").
	Wikipedia func(lang string) string
	Commons   string
	FanartTV  string
	CoverArt  string
}

var DefaultEndpoints = Endpoints{
	MusicBrainz: "https://musicbrainz.org",
	Wikidata:    "https://www.wikidata.org",
	Wikipedia:   func(lang string) string { return "https://" + lang + ".wikipedia.org" },
	Commons:     "https://commons.wikimedia.org",
	FanartTV:    "https://webservice.fanart.tv",
	CoverArt:    "https://coverartarchive.org",
}

// entry is what the online services know about one artist name.
type entry struct {
	MBID        string       `json:"mbid,omitempty"`
	Wikidata    string       `json:"wikidata,omitempty"`
	Image       string       `json:"image,omitempty"` // file name in the cache dir
	ImageSource string       `json:"imageSource,omitempty"`
	ImageAt     int64        `json:"imageAt,omitempty"`
	Keyed       bool         `json:"keyed,omitempty"` // a fanart.tv key was set
	Bio         string       `json:"bio,omitempty"`
	BioSource   *source.Link `json:"bioSource,omitempty"`
	BioAt       int64        `json:"bioAt,omitempty"`
}

func fresh(at int64, found bool, now time.Time) bool {
	ttl := notFoundTTL
	if found {
		ttl = foundTTL
	}
	return at > 0 && now.Sub(time.Unix(at, 0)) < ttl
}

// online looks artists up on the web. Answers, found or not, are cached on
// disk; a failed request (offline, rate limited) is not, so it is asked
// again next time.
type online struct {
	dir   string
	ep    Endpoints
	http  *http.Client
	agent string
	lang  string
	keys  func(provider string) string
	now   func() time.Time

	sem chan struct{}
	mu  sync.Mutex
	// inflight has one channel per artist being looked up; others wait.
	inflight map[string]chan struct{}
	mbNext   time.Time
	mbGap    time.Duration
	// mbBackoff is the first wait after a busy answer that names no time.
	mbBackoff time.Duration
	// mbHold is until when nothing goes to MusicBrainz, mbBusy the busy
	// answers in a row.
	mbHold time.Time
	mbBusy int
	// mbWaiting counts the requests somebody waits for; others give way.
	mbWaiting int
	// work runs what asks again behind an answer; refreshing counts it.
	work       *lifecycle.Group
	refreshing int
}

// maxRefreshes bounds the old pictures asked for again at once.
const maxRefreshes = 16

func newOnline(dir, version, lang string, keys func(string) string) *online {
	if version == "" {
		version = "dev"
	}
	return &online{dir: dir, ep: DefaultEndpoints, http: &http.Client{Timeout: callTimeout},
		agent: "dmusic/" + version + " (+https://github.com/duxlabs-dev/dux-music)", lang: lang, keys: keys,
		now: time.Now, sem: make(chan struct{}, lookups), inflight: map[string]chan struct{}{},
		mbGap: musicBrainzGap, mbBackoff: mbBackoff, work: lifecycle.New()}
}

func cacheKey(name string) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name))))
	return fmt.Sprintf("%x", h[:10])
}

func (o *online) load(key string) entry {
	var e entry
	if data, err := os.ReadFile(filepath.Join(o.dir, key+".json")); err == nil {
		_ = json.Unmarshal(data, &e)
	}
	return e
}

func (o *online) save(key string, e entry) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(filepath.Join(o.dir, key+".json"), data, 0o600)
}

// lookup returns what is known about name, asking the services for the
// parts (image, biography) that aren't cached yet. mbid may be empty.
func (o *online) lookup(ctx context.Context, name, mbid string, image bool) (entry, error) {
	key := cacheKey(name)
	for {
		e := o.load(key)
		// a picture not found without a fanart.tv key is asked again once there is one
		if image && fresh(e.ImageAt, e.Image != "", o.now()) && (e.Image != "" || e.Keyed || o.keys(ProviderFanartTV) == "") ||
			!image && fresh(e.BioAt, e.Bio != "", o.now()) {
			return e, nil
		}
		// An old picture shows at once and is asked for again behind it.
		if image && o.has(e.Image) {
			o.refresh(key, name, mbid, e)
			return e, nil
		}
		o.mu.Lock()
		wait, busy := o.inflight[key]
		if !busy {
			wait = make(chan struct{})
			o.inflight[key] = wait
		}
		o.mu.Unlock()
		if busy {
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return entry{}, ctx.Err()
			}
		}
		e, err := o.fetch(ctx, key, name, mbid, e, image)
		o.mu.Lock()
		delete(o.inflight, key)
		close(wait)
		o.mu.Unlock()
		return e, err
	}
}

// has says whether a found picture is on disk.
func (o *online) has(image string) bool {
	if image == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(o.dir, image))
	return err == nil
}

// refresh asks for an old picture again, unless that is running already.
func (o *online) refresh(key, name, mbid string, old entry) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, busy := o.inflight[key]; busy || o.refreshing >= maxRefreshes {
		return
	}
	done := make(chan struct{})
	ran := o.work.Go(func() {
		ctx, cancel := context.WithTimeout(o.work.Context(), onlineWait)
		defer cancel()
		if _, err := o.fetch(ctx, key, name, mbid, old, true); err != nil {
			log.Debugf("artist picture of %s: %v", name, err)
		}
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.inflight, key)
		o.refreshing--
		close(done)
	})
	if ran {
		o.inflight[key] = done
		o.refreshing++
	}
}

func (o *online) fetch(ctx context.Context, key, name, mbid string, e entry, image bool) (entry, error) {
	release, err := o.take(ctx)
	if err != nil {
		return e, err
	}
	defer release()
	if mbid != "" && e.MBID != mbid {
		e.MBID, e.Wikidata = mbid, ""
	}
	if e.MBID == "" {
		if e.MBID, err = o.musicBrainzID(ctx, name, nil); err != nil {
			return e, err
		}
	}
	if e.MBID != "" && e.Wikidata == "" {
		if e.Wikidata, err = o.wikidataID(ctx, e.MBID); err != nil {
			return e, err
		}
	}
	if image {
		err = o.findImage(ctx, key, name, &e)
	} else {
		err = o.findBio(ctx, &e)
	}
	if err != nil {
		return e, err
	}
	return e, o.save(key, e)
}

// waited says somebody waits for the answer: such a request sits out a hold.
func waited(ctx context.Context) bool { return source.PriorityOf(ctx) == source.PriorityForeground }

// take holds one of the background lookups' places. Waited requests are few and
// take none, so that they don't queue behind the others.
func (o *online) take(ctx context.Context) (release func(), err error) {
	if waited(ctx) {
		return func() {}, nil
	}
	select {
	case o.sem <- struct{}{}:
		return func() { <-o.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (o *online) findImage(ctx context.Context, key, name string, e *entry) error {
	type provider struct {
		name string
		url  func() (string, error)
	}
	providers := []provider{
		{"fanart.tv", func() (string, error) { return o.fanartImage(ctx, e.MBID) }},
		{"Wikimedia Commons", func() (string, error) { return o.commonsImage(ctx, e.Wikidata) }},
	}
	e.Image, e.ImageSource = "", ""
	for _, p := range providers {
		u, err := p.url()
		if err != nil {
			return err
		}
		if u == "" {
			continue
		}
		file, err := o.download(ctx, key, u)
		if errors.Is(err, source.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		e.Image, e.ImageSource = file, p.name
		break
	}
	e.ImageAt, e.Keyed = o.now().Unix(), o.keys(ProviderFanartTV) != ""
	return nil
}

func (o *online) findBio(ctx context.Context, e *entry) error {
	e.Bio, e.BioSource = "", nil
	text, link, err := o.wikipediaBio(ctx, e.Wikidata)
	if err != nil {
		return err
	}
	e.Bio, e.BioSource, e.BioAt = text, link, o.now().Unix()
	return nil
}

// errTransient marks a failure worth retrying later (offline, rate limit,
// server error), which is not cached as "not found".
var errTransient = errors.New("try again later")

// getJSON fetches u into out; a 404 leaves out empty and is no error.
func (o *online) getJSON(ctx context.Context, u string, out any) error {
	body, err := o.get(ctx, u, maxJSON)
	if errors.Is(err, source.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (o *online) get(ctx context.Context, u string, limit int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", o.agent)
	req.Header.Set("Accept", "application/json")
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", errTransient, redact(err.Error()))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest:
		return nil, source.ErrNotFound
	case resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusTooManyRequests:
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return nil, &busyError{host: req.URL.Host, status: resp.StatusCode,
			after: time.Duration(min(max(secs, 0), int(mbBackoffMax/time.Second))) * time.Second}
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: %s answered HTTP %d", errTransient, req.URL.Host, resp.StatusCode)
	}
	return source.ReadCapped(resp.Body, limit)
}

// busyError is a service saying it has too much to do; after is how long it
// asks to be left alone, 0 when it doesn't say.
type busyError struct {
	host   string
	status int
	after  time.Duration
}

func (e *busyError) Error() string {
	return fmt.Sprintf("%v: %s answered HTTP %d", errTransient, e.host, e.status)
}

func (e *busyError) Unwrap() []error { return []error{errTransient, source.ErrBusy} }

// errHeld is a request not sent because of an earlier busy answer.
var errHeld = fmt.Errorf("%w: MusicBrainz is busy: %w", errTransient, source.ErrBusy)

// redact drops query strings (API keys) from an error text.
func redact(s string) string {
	if i := strings.Index(s, "?"); i >= 0 {
		end := strings.IndexAny(s[i:], " \"")
		if end < 0 {
			return s[:i]
		}
		return s[:i] + s[i+end:]
	}
	return s
}

// download stores an image under key and returns its file name; ErrNotFound
// when the answer isn't an image.
func (o *online) download(ctx context.Context, key, u string) (string, error) {
	data, err := o.get(ctx, u, source.MaxCover)
	if err != nil {
		return "", err
	}
	ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"}[http.DetectContentType(data)]
	if ext == "" {
		return "", source.ErrNotFound
	}
	name := key + ext
	return name, atomicfile.WriteFile(filepath.Join(o.dir, name), data, 0o600)
}

// musicBrainz fetches path from MusicBrainz at its one request a second.
// While it is held back after a busy answer, a request somebody waits for
// sits that out and asks again; any other fails at once. allowed, if set, is
// asked once the turn has come; when it says no, nothing is sent.
func (o *online) musicBrainz(ctx context.Context, path string, allowed func() bool, out any) error {
	first := waited(ctx)
	if first {
		o.addWaiting(1)
		defer o.addWaiting(-1)
	}
	for {
		if err := o.turn(ctx, first); err != nil {
			return err
		}
		if allowed != nil && !allowed() {
			return nil
		}
		err := o.getJSON(ctx, o.ep.MusicBrainz+path, out)
		o.answered(err)
		var busy *busyError
		if !first || !errors.As(err, &busy) {
			return err
		}
	}
}

func (o *online) addWaiting(n int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.mbWaiting += n
}

// turn returns once a request may go to MusicBrainz, and takes its second.
func (o *online) turn(ctx context.Context, first bool) error {
	for {
		o.mu.Lock()
		now := o.now()
		held := now.Before(o.mbHold)
		at := o.mbNext
		if o.mbHold.After(at) {
			at = o.mbHold
		}
		if !now.Before(at) && (first || o.mbWaiting == 0) {
			o.mbNext = now.Add(o.mbGap)
			o.mu.Unlock()
			return nil
		}
		o.mu.Unlock()
		if held && !first {
			return errHeld
		}
		pause := at.Sub(now)
		if pause <= 0 {
			pause = mbYield
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// answered sets or lifts the hold by what MusicBrainz said.
func (o *online) answered(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var busy *busyError
	switch {
	case errors.As(err, &busy):
		o.mbBusy = min(o.mbBusy+1, 8)
		o.mbHold = o.now().Add(o.hold(busy.after))
	case err == nil:
		o.mbBusy = 0
	}
}

// hold is how long to stay away after the mbBusy-th busy answer in a row, which
// named the time named, 0 for none. Callers hold mu.
func (o *online) hold(named time.Duration) time.Duration {
	if named == 0 {
		return min(o.mbBackoff<<(o.mbBusy-1), mbBackoffMax)
	}
	grown := mbFloor
	for range o.mbBusy - 1 {
		grown = min(grown*3/2, mbGrownMax)
	}
	wait := max(named, grown)
	// jitter, so that everybody refused at once doesn't return at once
	return wait + rand.N(wait/5)
}

// musicBrainzID searches the artist by name and takes only a confident,
// same-named match.
func (o *online) musicBrainzID(ctx context.Context, name string, allowed func() bool) (string, error) {
	var r struct {
		Artists []struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Score int    `json:"score"`
		} `json:"artists"`
	}
	q := url.Values{"query": {`artist:"` + strings.ReplaceAll(name, `"`, ``) + `"`}, "fmt": {"json"}, "limit": {"3"}}
	if err := o.musicBrainz(ctx, "/ws/2/artist/?"+q.Encode(), allowed, &r); err != nil {
		return "", err
	}
	for _, a := range r.Artists {
		if a.Score >= 90 && strings.EqualFold(a.Name, name) {
			return a.ID, nil
		}
	}
	return "", nil
}

// genresKept bounds the genres of one artist.
const genresKept = 8

func (o *online) genres(ctx context.Context, names []string, allowed func() bool) (map[string][]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	type tag struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	var r struct {
		Artists []struct {
			Name string `json:"name"`
			Tags []tag  `json:"tags"`
		} `json:"artists"`
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = `"` + strings.NewReplacer(`"`, ``, `\`, ``).Replace(n) + `"`
	}
	q := url.Values{"query": {"artist:(" + strings.Join(quoted, " OR ") + ")"}, "fmt": {"json"}, "limit": {"100"}}
	asked := false
	may := func() bool {
		asked = allowed == nil || allowed()
		return asked
	}
	if err := o.musicBrainz(ctx, "/ws/2/artist/?"+q.Encode(), may, &r); err != nil || !asked {
		return nil, err
	}
	byKey := map[string]string{}
	for _, n := range names {
		byKey[source.NameKey(n)] = n
	}
	out, votes := map[string][]string{}, map[string]int{}
	for _, a := range r.Artists {
		name, ok := byKey[source.NameKey(a.Name)]
		total := 0
		for _, t := range a.Tags {
			total += max(t.Count, 0)
		}
		// Of namesakes it is likely the one most people tagged.
		if !ok || out[name] != nil && total <= votes[name] {
			continue
		}
		slices.SortStableFunc(a.Tags, func(x, y tag) int { return cmp.Compare(y.Count, x.Count) })
		genres := []string{}
		for _, t := range a.Tags {
			if g := source.Clean(t.Name); g != "" && len(g) <= 64 && t.Count > 0 && len(genres) < genresKept {
				genres = append(genres, g)
			}
		}
		out[name], votes[name] = genres, total
	}
	return out, nil
}

// wikidataID follows the artist's Wikidata link on MusicBrainz.
func (o *online) wikidataID(ctx context.Context, mbid string) (string, error) {
	var r struct {
		Relations []struct {
			Type string `json:"type"`
			URL  struct {
				Resource string `json:"resource"`
			} `json:"url"`
		} `json:"relations"`
	}
	if err := o.musicBrainz(ctx, "/ws/2/artist/"+url.PathEscape(mbid)+"?inc=url-rels&fmt=json", nil, &r); err != nil {
		return "", err
	}
	for _, rel := range r.Relations {
		if rel.Type == "wikidata" {
			if i := strings.LastIndex(rel.URL.Resource, "/"); i >= 0 && strings.HasPrefix(rel.URL.Resource[i+1:], "Q") {
				return rel.URL.Resource[i+1:], nil
			}
		}
	}
	return "", nil
}

type wikidataEntity struct {
	Claims map[string][]struct {
		Mainsnak struct {
			Datavalue struct {
				Value json.RawMessage `json:"value"`
			} `json:"datavalue"`
		} `json:"mainsnak"`
	} `json:"claims"`
	Sitelinks map[string]struct {
		Title string `json:"title"`
	} `json:"sitelinks"`
}

func (o *online) wikidata(ctx context.Context, qid string) (wikidataEntity, error) {
	var r struct {
		Entities map[string]wikidataEntity `json:"entities"`
	}
	err := o.getJSON(ctx, o.ep.Wikidata+"/wiki/Special:EntityData/"+url.PathEscape(qid)+".json", &r)
	return r.Entities[qid], err
}

// commonsImage is the Wikidata image (P18) as a scaled Commons file.
func (o *online) commonsImage(ctx context.Context, qid string) (string, error) {
	if qid == "" {
		return "", nil
	}
	ent, err := o.wikidata(ctx, qid)
	if err != nil || len(ent.Claims["P18"]) == 0 {
		return "", err
	}
	var file string
	if json.Unmarshal(ent.Claims["P18"][0].Mainsnak.Datavalue.Value, &file) != nil || file == "" {
		return "", nil
	}
	return o.ep.Commons + "/wiki/Special:FilePath/" + url.PathEscape(file) + "?width=600", nil
}

// wikipediaBio is the summary of the artist's Wikipedia article in the
// system language, else in English.
func (o *online) wikipediaBio(ctx context.Context, qid string) (string, *source.Link, error) {
	if qid == "" {
		return "", nil, nil
	}
	ent, err := o.wikidata(ctx, qid)
	if err != nil {
		return "", nil, err
	}
	for _, lang := range []string{o.lang, "en"} {
		link, ok := ent.Sitelinks[lang+"wiki"]
		if lang == "" || !ok {
			continue
		}
		var r struct {
			Extract     string `json:"extract"`
			ContentURLs struct {
				Desktop struct {
					Page string `json:"page"`
				} `json:"desktop"`
			} `json:"content_urls"`
		}
		title := url.PathEscape(strings.ReplaceAll(link.Title, " ", "_"))
		if err := o.getJSON(ctx, o.ep.Wikipedia(lang)+"/api/rest_v1/page/summary/"+title, &r); err != nil {
			return "", nil, err
		}
		if text := source.PlainText(r.Extract); text != "" {
			return text, &source.Link{Name: "Wikipedia", URL: r.ContentURLs.Desktop.Page}, nil
		}
	}
	return "", nil, nil
}

func (o *online) fanartImage(ctx context.Context, mbid string) (string, error) {
	key := o.keys(ProviderFanartTV)
	if key == "" || mbid == "" {
		return "", nil
	}
	var r struct {
		Thumbs []struct {
			URL string `json:"url"`
		} `json:"artistthumb"`
	}
	if err := o.getJSON(ctx, o.ep.FanartTV+"/v3/music/"+url.PathEscape(mbid)+"?"+url.Values{"api_key": {key}}.Encode(), &r); err != nil {
		return "", err
	}
	if len(r.Thumbs) == 0 {
		return "", nil
	}
	return r.Thumbs[0].URL, nil
}
