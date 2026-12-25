package lyrics

import (
	"testing"

	duxlyrics "github.com/duxlabs-dev/dux-go/lyrics"
	"github.com/stretchr/testify/assert"
)

func TestEventsCarryTheReadingOfEachLine(t *testing.T) {
	var got []Event
	s := newService(t, Config{CacheDir: t.TempDir(), ConfigDir: t.TempDir(), DataDir: t.TempDir(),
		Publish: func(_ string, data any) { got = append(got, data.(Event)) }, HasSubscriber: func(string) bool { return false }})
	synced := &duxlyrics.Result{Found: true, Lyrics: duxlyrics.Lyrics{Synced: []duxlyrics.Line{{Start: 1, Text: "Привет"}, {Start: 2, Text: "oh"}}, Plain: "other"}}
	plain := &duxlyrics.Result{Found: true, Lyrics: duxlyrics.Lyrics{Plain: "\n\nΓεια\noh\n"}}
	latin := &duxlyrics.Result{Found: true, Lyrics: duxlyrics.Lyrics{Plain: "oh"}}
	for _, r := range []*duxlyrics.Result{synced, plain, latin} {
		s.publish(Event{Result: r})
	}

	assert.Equal(t, []string{"Privet", ""}, got[0].Latin, "one per synced line")
	assert.Equal(t, []string{"Geia", ""}, got[1].Latin, "one per line of the trimmed plain text")
	assert.Nil(t, got[2].Latin)
}
