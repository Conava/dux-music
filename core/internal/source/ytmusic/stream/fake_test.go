package stream

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testVideoID = "LUjGtyYEi90"

// fakeYT stands in for youtube.com and googlevideo.com. Like the real one it
// answers a Range header with 403 and serves a slice for &range=a-b.
type fakeYT struct {
	*httptest.Server
	data []byte

	mu          sync.Mutex
	visitorHits int
	playerHits  int
	rangeHeader int // requests that carried a Range header
	rangeParam  int
	refusals    int  // media requests answered with 403
	fail403     int  // answer this many next media requests with 403
	hop         bool // redirect each media request once, to the same host
	capped      bool
	playerBody  string            // served instead of the fixture when set
	bodies      map[string]string // the same, for one client by its X-YouTube-Client-Name
	clients     []string          // the client of each player request
	visitorSeen []string
	limited     string // Retry-After of a 429 from the player, "-" for none
	address     string // media URLs work only from the address they were asked for
	visitorGate func() // called before the visitor request is answered, when set
	swData      string // served instead of the visitor data when set
	page        string // the service's front page
}

func newFakeYT(t *testing.T, size int) *fakeYT {
	t.Helper()
	f := &fakeYT{data: make([]byte, size)}
	for i := range f.data {
		f.data[i] = byte(i*7 + i>>8)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/sw.js_data", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.visitorHits++
		gate, sw := f.visitorGate, f.swData
		f.mu.Unlock()
		if gate != nil {
			gate()
		}
		if sw != "" {
			fmt.Fprint(w, sw)
			return
		}
		fmt.Fprint(w, ")]}'\n[[\"yt.sw.adr\",null,[[[\"en\",\"US\",null,\"1.2.3.4\",null,null,null,null,null,null,null,\"\",\"\",\"CgtuTERhbWhxeElkWSizjPHYBjIKCgJVUxIEGgAgbEgB%3D%3D\",null]]]]]")
	})
	mux.HandleFunc("/youtubei/v1/player", f.player)
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		fmt.Fprint(w, f.page)
	})
	mux.HandleFunc("/videoplayback", f.media)
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeYT) mediaURL(itag int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fmt.Sprintf("%s/videoplayback?expire=%d&itag=%d&clen=%d&ip=%s", f.URL, time.Now().Add(5*time.Hour).Unix(), itag, len(f.data), f.address)
}

func (f *fakeYT) player(w http.ResponseWriter, r *http.Request) {
	var asked struct {
		VideoID string `json:"videoId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&asked)
	f.mu.Lock()
	f.playerHits++
	f.visitorSeen = append(f.visitorSeen, r.Header.Get("X-Goog-Visitor-Id"))
	client := r.Header.Get("X-YouTube-Client-Name")
	f.clients = append(f.clients, client)
	override, limited := f.playerBody, f.limited
	if b, ok := f.bodies[client]; ok {
		override = b
	}
	f.mu.Unlock()
	if limited != "" {
		w.Header().Set("Retry-After", limited)
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	if override != "" {
		fmt.Fprint(w, override)
		return
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "player-visionos.json"))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		http.Error(w, "bad", 500)
		return
	}
	doc["videoDetails"].(map[string]any)["videoId"] = asked.VideoID
	for _, af := range doc["streamingData"].(map[string]any)["adaptiveFormats"].([]any) {
		m := af.(map[string]any)
		itag := int(m["itag"].(float64))
		m["url"] = f.mediaURL(itag)
		m["contentLength"] = strconv.Itoa(len(f.data))
	}
	_ = json.NewEncoder(w).Encode(doc)
}

func (f *fakeYT) media(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if f.hop && r.URL.Query().Get("hopped") == "" {
		f.mu.Unlock()
		http.Redirect(w, r, r.URL.RequestURI()+"&hopped=1", http.StatusFound)
		return
	}
	if r.Header.Get("Range") != "" {
		f.rangeHeader++
		f.mu.Unlock()
		http.Error(w, "range header", http.StatusForbidden)
		return
	}
	if f.fail403 > 0 || r.URL.Query().Get("ip") != f.address {
		f.fail403 = max(0, f.fail403-1)
		f.refusals++
		f.mu.Unlock()
		http.Error(w, "expired", http.StatusForbidden)
		return
	}
	capped := f.capped
	f.rangeParam++
	f.mu.Unlock()
	spec := r.URL.Query().Get("range")
	if spec == "" {
		// Without &range= googlevideo serves about the first MiB.
		w.Write(f.data[:min(len(f.data), 1<<20)])
		return
	}
	a, b, ok := strings.Cut(spec, "-")
	lo, err1 := strconv.Atoi(a)
	hi, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil || lo < 0 || hi < lo || lo >= len(f.data) {
		http.Error(w, "bad range", http.StatusBadRequest)
		return
	}
	if capped && lo >= 1<<20 {
		http.Error(w, "po token", http.StatusForbidden)
		return
	}
	hi = min(hi, len(f.data)-1)
	w.Header().Set("Content-Length", strconv.Itoa(hi-lo+1))
	w.Write(f.data[lo : hi+1])
}

func (f *fakeYT) set(fn func(*fakeYT)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeYT) get(fn func(*fakeYT) int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fn(f)
}

func itoa(n int) string { return strconv.Itoa(n) }
