package recommend

import "time"

const day = 24 * time.Hour

// What a listen says, by the share of the track that was heard. A skip in the
// first earlySeconds counts in full, one up to earlyShare in part, and one
// between earlyShare and fullShare says nothing.
const (
	fullShare    = 0.66
	earlyShare   = 0.33
	earlySeconds = 30
	partSkip     = 0.6
)

// How much a finished and a skipped listen weigh by how the track came on.
const (
	finishedPicked  = 1.0
	finishedNext    = 0.7
	finishedShuffle = 0.5
	finishedAuto    = 0.4
	finishedUnknown = 0.5
	skippedPicked   = 0.3
	skippedNext     = 0.5
	skippedAuto     = 0.7
)

const (
	// After about this many tracks in a row without a touch nobody may be there.
	unattendedAt    = 25.0
	unattendedSlope = 4.0

	// Half of a listen's weight stands for the mood and half for lasting taste.
	moodHalfLife  = 30.0
	tasteHalfLife = 540.0
	markHalfLife  = 3 * 365.0

	trackDoubt  = 3.0
	albumDoubt  = 4.0
	artistDoubt = 20.0
	// One song on repeat or one busy day doesn't make a favorite artist.
	artistPerTrack = 10.0
	artistPerDay   = 3.0
	// What holding an artist's songs adds at most, half of it with librarySongs.
	libraryMark  = 2.0
	librarySongs = 10.0
	// featuredShare is what every artist after the first gets.
	featuredShare = 0.5
	// unheardShare is what an unheard track takes of its artist's taste.
	unheardShare = 0.6

	likeMark      = 3.0
	followMark    = 10.0
	artistLike    = 1.0
	playlistMark  = 2.0
	takenOutMark  = -1.0
	fourStarsMark = 1.5
)

// How a suggestion that was ignored or taken moves its artist, see visibility.
const (
	exposedPassed = 1.0
	exposedSeen   = 0.5
	exposedBelow  = 0.7
	belowRow      = 3
	takenPlayed   = 1.0
	takenOpened   = 0.3

	takenHalfLife   = 120.0
	exposedHalfLife = 30.0
	priorDays       = 20.0
	usualTaken      = 12.0
	usualExposed    = 200.0
	minRate         = 0.02
	maxRate         = 0.25
	boostPower      = 0.2
	demotePower     = 0.3
	minVisible      = 0.70
	maxVisible      = 1.20
	// lessVisible is for an artist the user wants less of.
	lessVisible    = 0.40
	lessFor        = 180 * day
	releaseVisible = 0.8

	tiredWeight   = 0.06
	tiredPower    = 0.7
	tiredHalfLife = 14.0
)

// How soon a track heard before comes back on a shelf that promises new things.
const (
	restDays      = 5.0
	heavyRotation = 15.0
	skippedRest   = 0.1
	skippedFor    = 30 * day
	// A track skipped by hand early on stays out of autoplay's way this long.
	pickSkippedRest = 0.3
	pickSkippedFor  = 7 * day
)

const tasteSway = 1.2

// Limits that keep Home from showing the same few artists.
const (
	homePerArtist = 2
	daysInARow    = 3
	daysOff       = 4
	// An artist is new to the listener below these.
	unknownListens = 3
	unknownExposed = 5
)

// What the shelves take.
const (
	startedDays = 14
	seedDays    = 60 * day
	seedAgain   = 14
	seedTries   = 8
	seedPlays   = 3
	seedTop     = 30
	olderSeed   = 0.3
	forgotten   = 90 * day
	forgottenOf = 0.4
	releaseDays = 60 * day

	timeListens = 500
	timeSpan    = 28 * day
	timeTaste   = 0.2

	weeklyTracks = 100
	weeklyKnown  = 20
	weeklyRest   = 60 * day
	weeklySoon   = 21 * day

	// How well a candidate fits, by what brought it.
	listFit    = 0.8
	similarFit = 0.7
	genreFit   = 0.35
	anyFit     = 0.15
)

// A policy names the ranking that placed an item: its version times 4, plus 1
// for a place given to something untried.
const (
	policyRanked = 1 << 2
	policyTryOut = policyRanked | 1
)
