package library

// knowsNothing is a source that tells videos from songs and has seen neither.
type knowsNothing struct{ plainSource }

func (knowsNothing) MusicVideo(string) bool { return false }
