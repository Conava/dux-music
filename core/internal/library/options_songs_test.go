package library

type songSource struct {
	plainSource
	on *[]bool
}

func (s songSource) SetPreferSongs(on bool) { *s.on = append(*s.on, on) }
