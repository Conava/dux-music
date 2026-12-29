pragma Singleton

import QtQuick
import Quickshell
import qs.Common

Singleton {
    readonly property real windowWidth: 1180
    readonly property real windowHeight: 820
    readonly property real windowMinWidth: 640
    readonly property real windowMinHeight: 480
    readonly property real screenMargin: 100
    readonly property real compactBreakpoint: 760
    readonly property real paneRadius: Theme.cornerRadiusL
    // how far into a circle's square its rim is at the corners
    readonly property real circleCornerShare: 0.146
    // M3 fade through: the incoming page grows from this scale
    readonly property real pageEnterScale: 0.92
    // the scale a page settles from when entered by Back or Forward
    readonly property real pageBackScale: 1.04
    // ms after the first page shows before the navigation entries' pages are built ahead
    readonly property int prebuildDelay: 1500
    // how long the pointer rests on a tile or row before its page is fetched ahead
    readonly property int prefetchDwell: 250
    // list rows enter staggered by this step, up to the cap
    readonly property real listStaggerStep: Theme.currentAnimationBaseDuration * 0.1
    readonly property real listStaggerMax: Theme.currentAnimationBaseDuration * 1.28
    // how far a snackbar and a settings page rise into place
    readonly property real listRise: Theme.spacingM
    // the cover's push in when a new one arrives
    readonly property real handoffScalePush: 0.05
    readonly property real popScale: 1.2
    readonly property real shakeDistance: Theme.spacingS
    readonly property int shakeCycles: 3
    // the full view's morph, as shares of the surface's growth: the pill's or panel's content is gone by the first, the
    // pages by the second, where the view starts to show
    readonly property real morphPagesFade: 0.3
    readonly property real morphViewCover: 0.6
    readonly property real pagePadding: Theme.spacingXL
    readonly property real pageHeaderHeight: Theme.fontSizeXXLarge + Theme.spacingXL + Theme.spacingM
    readonly property real gridCellWidth: 184
    // Appearance → Density also sets the gap around a tile's art, the caption padding and the spacing between sections
    readonly property real tileInset: Theme.spacingS + Theme.densityLevel * Theme.spacingXS
    readonly property real captionPadding: Theme.spacingM * 2 + Theme.densityLevel * Theme.spacingXS
    readonly property real sectionSpacing: Theme.spacingL + Theme.densityLevel * Theme.spacingS
    readonly property real shelfSpacing: Theme.spacingXL + Theme.densityLevel * Theme.spacingS
    // the room above a tile's cover for the sheets of an album's stack; a tile's hover surface starts one inset above
    // the top of its own stack, so a cover without sheets has its surface start lower
    readonly property real tileStackRoom: tileInset
    // what a tile takes below its art, the room for the stack included
    readonly property real gridCaptionHeight: Theme.fontSizeMedium + Theme.fontSizeSmall + captionPadding + tileStackRoom
    // tile size Large draws its caption a step larger
    readonly property real gridCaptionHeightL: Theme.fontSizeLarge + Theme.fontSizeMedium + captionPadding + tileStackRoom
    // the line that says why the app suggests a tile, below its caption
    readonly property real tileReasonHeight: Math.ceil(Theme.fontSizeSmall * 1.3) + Theme.spacingXXS
    // a tile's play button at tile sizes Medium and Large, between the S and M button heights
    readonly property real tilePlayButtonSize: (Theme.buttonHeightS + Theme.buttonHeightM) / 2
    // the Sources tab fits as many cards of at least this width as it can
    readonly property real sourceCardMinWidth: 280
    readonly property real shelfArtSize: 152
    // M3 title-large
    readonly property int shelfTitleSize: Math.round(Theme.fontScale * 22)
    // the page header's cover tint: its opacity at the top, fading to nothing over this height
    readonly property real pageTintAlpha: 0.32
    readonly property real pageTintHeight: 360
    // Side by side applies to pages at least this wide; the cover card takes this share beside the tracks
    readonly property real albumSideBySideMinWidth: 960
    readonly property real albumPaneRatio: 1 / 2.7
    // the card stops growing here, so a very wide window gives the extra to the track list
    readonly property real albumPaneMaxWidth: 480
    readonly property real speedDialMinTileWidth: 192
    readonly property int shelfLimit: 12
    // a Home list shelf set to Auto columns splits into columns at least this wide
    readonly property int listColumnMinWidth: 440
    // a ranked shelf's rows per column and its most columns
    readonly property int rankedRows: 5
    readonly property int rankedColumns: 2
    // a Home shelf row keeps at least this much for its title before the length and the library badge go
    readonly property real shelfRowTitleMin: 128
    // the album's least share of a shelf row's second line; the artist gets the rest
    readonly property real shelfRowAlbumShare: 0.35
    readonly property real detailArtSize: 232
    // the card form's cover shrinks to this before the card scrolls
    readonly property real detailCardMinArtSize: 120
    // an artist's biography before "Show more"
    readonly property int biographyLines: 4
    // a cover's sheets: a row's step is its cover's width over the divisor, between the minimum and the maximum; a sheet sits in
    // by its peek times the ratio and is tinted toward the secondary text by the mix
    readonly property real sheetMinStep: 2
    readonly property real sheetMaxStep: 4
    readonly property real sheetStepDivisor: 12
    readonly property real sheetInsetRatio: 1.5
    readonly property real sheetMix: 0.6
    readonly property real sheetFrontOpacity: 0.9
    readonly property real sheetRearOpacity: 0.6
    readonly property real rowArtSize: Theme.avatarSize + Theme.spacingXS
    // list rows (tracks, albums, the queue) form one connected group on this surface
    readonly property color listRowColor: SettingsMetrics.rowColor
    readonly property real headerSearchWidth: 360
    // Appearance → Density: each step from Default adds or takes this much row height
    readonly property real densityStep: Theme.densityLevel * Theme.spacingS
    readonly property real listRowHeight: Theme.listItemHeight + densityStep
    readonly property real listRowTwoLineHeight: Theme.listItemTwoLineHeight + densityStep
    readonly property real barArtSize: Theme.buttonHeightM
    readonly property real barHeight: Theme.buttonHeightM + mediaSeekbarHeight + Theme.spacingS * 3
    readonly property real barInfoWidth: 280
    // the bar's info block and seekbar shrink to these before buttons move into the overflow menu
    readonly property real barInfoMinWidth: 160
    // the most of the bar, beside the right zone, the left zone may take: the rest is the seekbar's
    readonly property real barLeftShare: 0.4
    readonly property real barSeekMinWidth: 120
    // the shell's media chrome metrics
    readonly property real mediaCardMargin: Theme.spacingL
    readonly property real mediaSeekbarHeight: 22
    // the styled seekbar: the slider's line, wave and handles, and the bar's thickness
    readonly property real seekLineWidth: 4
    readonly property real seekWaveAmplitude: 3
    readonly property real seekWavelength: 40
    // in radians a second; negative moves it with the playback
    readonly property real seekWaveSpeed: -Math.PI * 2 / 1.6
    readonly property real seekHandleHeight: 28
    readonly property real seekDotSize: 16
    readonly property real seekBarThickness: 12
    // a now-playing line that doesn't fit runs round at this speed (px/s) and step (ms), after the hold (ms) at its start, with
    // the gap before its copy comes round
    readonly property real mediaTextScrollSpeed: 40
    readonly property int mediaTextScrollStep: 30
    readonly property int mediaTextScrollHold: 2000
    readonly property real mediaTextScrollGap: Theme.spacingXL * 2
    readonly property real accentTrackAlpha: 0.28
    readonly property real volumePanelWidth: 280
    readonly property real queueWidth: 380
    // the narrowest page area the side panel opens in by itself: the page beside it stays as wide as a non-compact one
    readonly property real autoPanelMinWidth: compactBreakpoint + Theme.windowInset + queueWidth
    // and what it takes on top to bring back a panel that a narrow window closed
    readonly property real autoPanelSlack: Theme.spacingXL
    // M3 modal side sheet: the page strip left uncovered when the panel overlays a compact window
    readonly property real compactPanelPeek: 56
    // the rail that opens over the page: its surface is solid from this share of its growth on
    readonly property real railSurfaceShare: 0.2
    // the bottom bar: less room per entry than this and the labels go
    readonly property real bottomEntryMinWidth: 60
    // the bottom bar's entries: larger than the header's, which keep the standard icon and pill
    readonly property real bottomEntryIconSize: Theme.iconSizeLarge
    readonly property real bottomIndicatorWidth: Theme.navigationIndicatorWidth + Theme.spacingL
    readonly property real bottomIndicatorHeight: Theme.navigationIndicatorHeight + Theme.spacingS
    readonly property real bottomPillHeight: Theme.buttonHeightS + Theme.spacingS
    readonly property real bottomEntryHeight: Theme.navigationHeight
    // a page's own search field in its header
    readonly property real scopedSearchWidth: 240
    readonly property real artShapeRatio: 0.46
    readonly property real columnNumberWidth: Theme.iconButtonSize
    // a row's length slot outside the columns: wide enough for an hour-long track, so the rows' ends line up
    readonly property real columnTimeWidth: Math.ceil(longestLength.advanceWidth) + Theme.spacingS
    readonly property real columnLibraryWidth: 140
    // the most of a narrow row's title line the sort value takes
    readonly property real sortValueShare: 0.4
    // a track row narrower than this drops favorite, rating, library, cloud and duration from its end: they would leave the title under 170
    readonly property real fullRowWidth: 480
    readonly property real columnGenreWidth: 120
    readonly property real columnYearWidth: Theme.buttonMinWidth
    readonly property real columnTitleMinWidth: Theme.buttonMinWidth
    readonly property real columnRatingWidth: 96
    // the title column's share of the free width, against the other columns' fill weights
    readonly property real titleColumnWeight: 3
    readonly property real eqBandLabelWidth: Theme.buttonMinWidth
    readonly property var playbackSpeeds: [0.5, 0.75, 1, 1.25, 1.5, 2]
    readonly property real tileSizeS: 128
    readonly property real tileSizeL: 232
    readonly property real lyricsScaleS: 0.8
    readonly property real lyricsScaleL: 1.25
    readonly property real lyricsLeadHeightDivisor: 12
    readonly property real lyricsLeadWidthDivisor: 11
    readonly property real lyricsLineInactiveScale: 0.8
    // lines and words not being sung: large text, so 3:1 at least, which a light surface needs more ink for
    readonly property real lyricsRestAlpha: ArtColors.lightSurfaces ? 0.55 : 0.45
    readonly property real lyricsLineInactiveAlpha: lyricsRestAlpha
    // seconds of cue time the fill is averaged over, so a word sung in a few frames still glides
    readonly property real lyricsSweepWindow: 0.24
    // width of the soft edge ahead of the fill, in row heights
    readonly property real lyricsSweepLead: 0.9
    readonly property int lyricsLineLinger: 500
    // a line grows and lights up over this share of the seconds since the line before it, within the bounds
    readonly property real lyricsMoveShare: 0.3
    readonly property real lyricsMoveMin: 0.4
    readonly property real lyricsMoveMax: 1
    // share of its move a line is on its way before it starts, so it is sung in place
    readonly property real lyricsLineLeadIn: 0.4
    // the karaoke view's lines are in place when they start
    readonly property real karaokeLineLeadIn: 1
    // a clock that steps back less than this (s) right after the centre advanced keeps the new row
    readonly property real lyricsFollowBackstepSlack: 1.5
    // lines of two voices that overlap by less don't count as sung together, in seconds
    readonly property real lyricsOverlapMin: 0.3
    // the list scrolls on a critically damped spring that settles in about ten time constants
    readonly property real lyricsScrollDuration: Theme.currentAnimationBaseDuration * 4
    readonly property real lyricsScrollRate: 10000 / Math.max(1, lyricsScrollDuration)
    readonly property real lyricsScrollStiffness: lyricsScrollRate * lyricsScrollRate
    readonly property real lyricsScrollDamping: 2 * lyricsScrollRate
    // the spring stops this close to the line and lands on it
    readonly property real lyricsScrollSettleDistance: 0.5
    readonly property real lyricsScrollSettleSpeed: 10
    // a line's scale change: a gentle start and a long settle
    readonly property var lyricsTrackCurve: [0.25, 0.3, 0.13, 1, 1, 1]
    // rows fade out over this share of the view's height towards its edges, up to the most below
    readonly property real lyricsEdgeFadeRatio: 0.2
    readonly property real lyricsEdgeFadeMax: Theme.spacingXL * 2
    readonly property real lyricsBreakGap: 5
    readonly property real lyricsBreakIndicatorScale: 1.2
    // the lyrics timing slider's step and its furthest either way, in seconds, as the daemon rounds and bounds it
    readonly property real lyricsNudgeStep: 0.5
    readonly property real lyricsNudgeMax: 20
    // two pixels a step for the slider, its labels and the margins; keys and the wheel hit every step
    readonly property real lyricsMenuWidth: lyricsNudgeMax * 2 / lyricsNudgeStep * 2 + Theme.spacingXL * 5
    // ms without new lyrics before the menu asks again what was done with them
    readonly property int lyricsRefetchDelay: 500
    // how often a drag of the lyrics timing slider sends its value, in ms
    readonly property int lyricsNudgeInterval: 100
    // below this view width the follow button shows only its icon
    readonly property real lyricsFollowLabelMinWidth: 240
    // the karaoke view: a line's size is a share of the room for the lines, between the bounds; the line after the next one
    // is drawn at a share of it
    readonly property real karaokeLeadHeightDivisor: 12
    readonly property real karaokeLeadWidthDivisor: 27
    readonly property real karaokeLeadMin: Theme.fontSizeXXLarge
    readonly property real karaokeLeadMax: Theme.fontSizeDisplayLarge * 2
    readonly property real karaokeAfterShare: 0.6
    // the share of the width a duet's lines and the centred ones wrap at, more of it in a narrow view
    readonly property real karaokeSideShare: 0.7
    readonly property real karaokeCentreShare: 0.86
    readonly property real karaokeNarrowSideShare: 0.92
    // a duet's lines stand side by side, so each takes less than half
    readonly property real karaokeLaneShare: 0.46
    readonly property real karaokeNarrowCentreShare: 0.96
    // where the two sides of the background start to blend, from each edge
    readonly property real karaokeBlendStart: 0.38
    readonly property real karaokeMarkWidth: Theme.spacingXL * 4
    readonly property real karaokeSeekWidth: 560
    // karaoke's fill ends sharp, with a bar and a glow at the current position
    readonly property real karaokeSweepLead: 2
    readonly property real karaokeMarkerWidth: Theme.spacingXS
    readonly property real karaokeGlowShare: 0.6
    readonly property real karaokeGlowOpacity: 0.35
    // the most of the view's width the voices' names take
    readonly property real karaokeLegendShare: 0.45
    readonly property int positionTick: 250
    // seconds between two steps of slow motion on a fast display
    readonly property real motionPace: 1 / 60
    // a small position correction fades out over about this long (ms) instead of jumping
    readonly property int positionEase: 600
    // the daemon reports a new track's position once it has played a second; until then the position runs
    // at most this far (s), so a track that is still loading doesn't jump back
    readonly property real positionLead: 1.25
    readonly property int outputDelayMax: 2000
    // how long the device picker says it searches when no cast device answers (ms)
    readonly property int castSearchTime: 6000
    // covers are asked for at this edge length, so servers send a small image
    readonly property int coverFetchSize: 600
    readonly property int coverFlushDelay: 50
    readonly property int searchLimit: 50
    readonly property int searchDelay: 250
    // the pause in typing after which the services are asked for suggestions
    readonly property int suggestPause: 400
    readonly property int searchMinLength: 2
    // the pause after typing before an online search starts
    readonly property int catalogSearchDelay: 400
    // how long Add library waits for a new library to reach the list before it closes
    readonly property int addedLibraryWait: 5000
    // the most track refs the daemon takes in one play request (its list bound)
    readonly property int queueRefsMax: 5000
    // the folder watcher reports changes every few seconds while files move
    readonly property int indexSettleDelay: 3000
    readonly property int trackPage: 500
    // the pages of the whole list after the first
    readonly property int trackPageNext: 1000
    // a track list longer than this is sorted a slice at a time, sortSlice ms each, so the window keeps answering
    readonly property int sortSlicedAbove: 20000
    readonly property int sortSlice: 20
    readonly property int sortStepItems: 1000
    // the most rows a change may add or take for the list to animate it
    readonly property int rowEditMax: 500
    // the daemon's bounds for a Played / Most played offline rule (10 MB to 100000 tracks), and the defaults
    readonly property real offlineRuleMinGB: 0.01
    readonly property int offlineRuleMaxTracks: 100000
    readonly property int offlineRuleDefaultTracks: 100
    readonly property real offlinePlayedDefaultBytes: 1e9
    // the search picker of albums, artists and playlists lists this many matches
    readonly property int offlinePickerLimit: 200
    readonly property int historyPage: 100
    readonly property int shelfFetchLimit: 50
    // the Most played page and shelves, merged over every library
    readonly property int mostPlayedLimit: 200
    readonly property int statsRefreshDelay: 1000
    // a position event this far from the running position means someone seeked
    readonly property real seekDetectThreshold: 1.5
    // the last stretch (ms) of the wait for the next lyric, watched frame by frame
    readonly property int lyricsWaitNear: 400
    // seconds a position report may move the clock before the lyrics schedule their next line again
    readonly property real lyricsResyncDrift: 0.15
    readonly property int snackbarDuration: 4000
    // how long a snackbar stays before a waiting one may take its place, and how long one may wait
    readonly property int noticeReadDuration: 3000
    readonly property int noticeMaxAge: 10000
    // how long a removal stays undoable
    readonly property int undoDuration: 5000
    // the floating player: one round pill that fills up as the track plays, the cover at its start
    readonly property real floatingHeight: Theme.buttonHeightM + Theme.spacingS
    readonly property real floatingMaxWidth: 720
    // gap below and beside the pill
    readonly property real floatingMargin: Theme.spacingL
    readonly property real floatingCoverSize: Theme.buttonHeightM - Theme.spacingS
    // the page's fade under the player reaches this far above it; the page ends this far above it, so the fade
    // stays below the page's controls and last row
    readonly property real floatingFadeAbove: 48
    readonly property real floatingEndGap: 24
    readonly property real floatingFadeHeight: floatingHeight + floatingFadeAbove
    // where along the fade the page color is whole
    readonly property real floatingFadeSolid: 0.78
    // the title's room before shuffle, then the heart, move into the ⋮ menu
    readonly property real floatingTitleMinWidth: 200
    readonly property real floatingTitleMaxWidth: 320
    // the play button, a little larger than the others
    readonly property real floatingPlayWidth: Theme.buttonHeightM + Theme.spacingL
    readonly property real floatingPlayHeight: Theme.buttonHeightS + Theme.spacingS
    // between shuffle and previous
    readonly property real floatingGroupGap: Theme.spacingM
    // how much of the accent the filled part takes over the pill's surface
    readonly property real floatingFillMixDark: 0.29
    readonly property real floatingFillMixLight: 0.34
    // the full view: the gap between the cover and the title column, and the least the column keeps beside the cover
    readonly property real fullStageGap: Theme.spacingXL * 2
    readonly property real fullInfoMinWidth: 320
    // the full view's layouts from this width on; below it the player stands alone with the rest in a bottom sheet
    readonly property real fullWideBreakpoint: 900
    // the window the settings' preview of the full view pictures
    readonly property real fullPreviewWidth: 1440
    readonly property real fullPreviewHeight: 900
    // the side layout's player column: its share of the view's width and its bounds
    readonly property real sidePlayerShare: 0.34
    readonly property real sidePlayerMinWidth: 360
    readonly property real sidePlayerMaxWidth: 720
    // a panel beside the player, and the gap between the two; below the minimum for each of two, one shows at a time
    readonly property real sidePaneGap: Theme.spacingXL + Theme.spacingS
    readonly property real sidePaneMinWidth: 280
    readonly property real sidePaneMaxWidth: 600
    // how much of a change between one and two panels passes with nothing in them
    readonly property real sidePaneSwapShare: 0.4
    // the bottom sheet's share of the view's height, and how far down a drag closes it as a share of the sheet
    readonly property real fullSheetShare: 0.74
    readonly property real fullSheetDismissShare: 1 / 3
    // the blurred cover behind the full view: decode size, MultiEffect blurMax and the surface scrim's opacity, which
    // rises from the first to the second as the cover's lightness departs from the surface's (text reads on the surface)
    readonly property int fullBlurSourceSize: 128
    readonly property int fullBlurMax: 64
    readonly property real fullBlurScrimAlpha: 0.45
    // the first-run setup: its column's width, how far a step slides in, the mode cards' preview, the Interface
    // step's miniature and the welcome page's orb, cover tiles and ring growth
    readonly property real setupWidth: 720
    readonly property real setupStepShift: Theme.spacingXL
    // the title over a step
    readonly property real setupHeadingSize: Math.round(Theme.fontScale * 40)
    // a step's width from which its list of facts runs in two columns
    readonly property real setupTwoColumnWidth: 640
    readonly property real modeCardWidth: 200
    readonly property real modeCardMinWidth: 140
    readonly property real modePreviewHeight: 104
    // the theme cards: the least width of one, its swatch (and shorter ones in the setup's single row), the play pill on it and the strip of key colors
    readonly property real themeCardMinWidth: 132
    readonly property real themeSwatchHeight: 76
    readonly property real themeRowSwatchHeight: 24
    readonly property real themePillWidth: 44
    readonly property real themePillHeight: 20
    readonly property real themeStripHeight: 12
    readonly property real themeRowStripHeight: 10
    // the Interface step: its width, the window width from which the lists and the miniature sit side by side, and
    // the miniature's own small scale. A stacked miniature leaves out the title and the bar and shrinks its rows.
    readonly property real setupSplitWidth: 1100
    readonly property real setupSplitMinWidth: 880
    readonly property real previewWidth: 400
    readonly property real previewHeight: 448
    readonly property real previewHeightStacked: 216
    readonly property real previewStackedScale: 0.8
    readonly property real previewTitleHeight: 18
    readonly property real previewBarHeight: 30
    readonly property real previewBarHeightConnected: 46
    readonly property real previewBarFloatingShare: 0.62
    readonly property real previewBarDot: 7
    readonly property real previewBarPill: 16
    readonly property real previewRailWidth: 112
    readonly property real previewEntryHeight: 26
    readonly property real previewIconSize: 14
    readonly property real previewTileSize: 38
    readonly property real previewCoverSize: 14
    readonly property real previewCardSize: 40
    readonly property real previewLineHeight: 4
    readonly property int previewTiles: 8
    readonly property real previewLabelSize: Math.round(Theme.fontScale * 11)
    readonly property real previewShelfSize: Math.round(Theme.fontScale * 10)
    readonly property real previewHeadingSize: Math.round(Theme.fontScale * 13)
    readonly property real welcomeOrbSize: 96
    readonly property real welcomeCoverSize: 64
    readonly property int welcomeCoverCount: 6
    readonly property real welcomeRingScale: 2
    readonly property real welcomeRingStartScale: 0.8
    readonly property real welcomeRingAlpha: 0.7
    readonly property real welcomeRingWidth: 2

    TextMetrics {
        id: longestLength
        font.pixelSize: Theme.fontSizeSmall
        text: "0:00:00"
    }

    // the mini player: its smallest size, what lies over the cover and the playlist picker
    readonly property real miniMinWidth: 340
    readonly property real miniMinHeight: 536
    readonly property real miniPlayWidth: Theme.buttonHeightM + Theme.spacingXL
    readonly property real miniPanelAlpha: 0.92
    readonly property real miniLyricsUnsungAlpha: 0.6
    readonly property int miniPanelBlur: 24
    readonly property real miniHeaderHeight: Theme.buttonHeightS + Theme.spacingS * 2
    readonly property real miniPickerWidth: 280
    readonly property real miniPickerRowHeight: 48
    readonly property real miniPickerEnterScale: 0.92
}
