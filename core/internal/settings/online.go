package settings

// Service is something that goes online besides the servers the user added.
// Whatever sends asks Allows, so a new one is a constant and a row here.
type Service int

const (
	Lyrics Service = iota
	ArtistInfo
	// Search is what the user searches for: the services' catalogs, suggestions
	// while typing and the matching of an imported list.
	Search
	// CatalogLookups search the same catalogs for suggestions, unprompted.
	CatalogLookups
	SimilarArtists
	ImprovedDiscovery
	ReleaseChecks
	PlayReports
	Discord
	DiscordCover
	SkipNonMusic
	// AIList is the list of AI artists and the label checks; each library has
	// its own switch for what they hide.
	AIList
	serviceCount
)

var services = [serviceCount]struct {
	on func(Settings) bool
	// older says it ran before the question about online services existed, so
	// an installation from then keeps it until the question is answered.
	older bool
}{
	Lyrics:            {func(s Settings) bool { return s.Lyrics }, true},
	ArtistInfo:        {func(s Settings) bool { return s.ArtistInfoOnline }, true},
	Search:            {func(s Settings) bool { return s.OnlineSearch }, true},
	CatalogLookups:    {func(s Settings) bool { return s.OnlineSearch }, false},
	SimilarArtists:    {func(s Settings) bool { return s.SimilarArtistsOnline }, false},
	ImprovedDiscovery: {func(s Settings) bool { return s.DiscoverAllSources }, false},
	ReleaseChecks:     {func(s Settings) bool { return s.CheckNewReleases }, false},
	PlayReports:       {func(s Settings) bool { return s.ReportPlays }, false},
	Discord:           {func(s Settings) bool { return s.DiscordPresence }, false},
	DiscordCover:      {func(s Settings) bool { return s.DiscordCover }, false},
	SkipNonMusic:      {func(s Settings) bool { return s.SkipNonMusic }, false},
	AIList:            {func(Settings) bool { return true }, true},
}

// Allows says whether v may be used: it is on, and the question about online
// services was answered or v is older than the question and so is this
// installation.
func (s Settings) Allows(v Service) bool {
	row := services[v]
	return row.on(s) && (s.ServicesSeen || row.older && s.beforeNotice)
}
