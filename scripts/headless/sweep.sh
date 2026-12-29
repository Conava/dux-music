#!/usr/bin/env bash
# Runs headless scenarios, several at a time. usage: sweep.sh quick | affected [base] | all | rows
# quick: the few scenarios of QUICK below, about two minutes, for every change.
# all: every scenario in the table below, JOBS at a time (default 4).
# rows: runs nothing; fails when a file of the UI is covered by no row of the table (part of `make lint`).
# affected: the scenarios whose row matches a file changed since BASE (default: the merge-base with origin/master),
# counting uncommitted and untracked files.
# DRY=1 only prints the pick.
# GAP_MAX, SEEN_MAX, DELAY and SETTLE reach the scenarios; the frame gap limits fail on a machine that is busy with other work.
# JOBS_MAX (default: a third of the CPU threads, at least 4) caps the sessions running on the machine at once, summed over every sweep and run (run.sh
# queues for a slot), so a second sweep waits instead of loading the first. HEADLESS_PROFILE=1 prints where each run's
# seconds went.
# Each run is its own session: private runtime dir, D-Bus, compositors, helper build and output. The make target
# builds dmusic-dev once before the first starts, and every run links that binary. Logs and results go to
# ~/.cache/dmusic-headless/<worktree>/sweeps/ (outputs.sh).
set -u
# The whole script is one group, so bash reads all of it before running any: editing it doesn't disturb a sweep.
{
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)

# scenario | environment | ERE over changed paths: the code it covers (each script's header says what it checks); slowest first
TABLE='
navstyles||^quickshell/Common/(NavFit|NavLayout|(UiConfig|UiLabels)|SettingsData)\.(js|qml)$|^quickshell/Modules/((MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|Router|PageHeader|PageScroll|FloatingPlayer|FloatingFill|NowPlayingBar)\.qml$|^quickshell/Widgets/D(FlexibleNavigationBar|ExpandedRail|BrandIcon)\.qml$|^quickshell/Modules/Settings/(NavStyleCards|PagesSettings)\.qml$
upgrade||^quickshell/Common/(Layouts\.js|SettingsData\.qml|(UiConfig|UiLabels)\.qml|NavLayout\.js)$|^quickshell/Modules/Router\.qml$|^quickshell/Common/Upgrade\.js$|^quickshell/Common/(SettingsData|StyleSource|(UiConfig|UiLabels))\.qml$|^quickshell/Common/(Layouts|NavLayout)\.js$|^quickshell/Modules/(Router|Snackbar)\.qml$|^core/internal/settings/|^quickshell/Common/LayoutMigrations\.js$
editing||^quickshell/Modules/(HomePage|ShelfEditFrame|AddShelfSheet|PageHeader)\.qml$|^quickshell/Modules/(AlbumPage|ArtistPage|PlaylistPage|PageEditor|DetailLayout|DetailTop|DetailHero|PageHeader|BrowseList|BrowsePage|HistoryPage|PageScroll)\.qml$|^quickshell/Common/EditSnapshot\.js$|^quickshell/Modules/(OnDemand|KeptLoader)\.qml$
handle||^quickshell/(Modules/((MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|PageHeader|Router|Settings/(SettingsView|SettingsWindow|SettingsTabs|AppearanceSettings))|Widgets/DWindowDragZone|Common/(StyleSource|SettingsData))\.qml$|^quickshell/Common/WindowChrome\.js$
motion||^quickshell/Modules/((MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|NowPlaying[A-Za-z]*|FullView[A-Za-z]*|FloatingFill|FloatingPlayer|SidePanel|PlayerArt|MediaSeekbar|QueueList)\.qml$|^quickshell/Widgets/D(ArtShape|FlexibleNavigationBar)\.qml$|^quickshell/Shaders/(frag/art_shape\.frag|qsb/art_shape\.frag\.qsb)$|^quickshell/Modules/CoverFlight\.qml$
feel||^quickshell/Modules/(QueueList|TrackList|AlbumArt|TextSlide|PlayerArt|FullView[A-Za-z]*|MediaSubtitle|ArtistLinks|NowPlaying[A-Za-z]*|MediaSeekbar|FloatingPlayer|FloatingFill|FavoriteButton|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|Router|SidePanel|LyricsView|LyricsLine|PageTint|AlbumPage|DetailHero|ArtistPage|PlaylistPage|StatisticsPage|Shelf|ShelfHeader|MediaTile|SpeedDialShelf|GenreChipsShelf|Snackbar|ContinueCard|ReorderRow|RowEnd|MediaRow|TrackRow|PickerSheet|BrowsePage|SearchPage|HistoryPage|PaneSwap|TrackMenu|ItemMenu|BrowseList|DetailLayout|StatisticsShelf|PlaysChart|StatsCard|TopArtists|PageEditor|[A-Za-z]*Dialog|Device(Button|List)|KeepButton|EmptyState|PageHeader|CountWidth|PlayButtons|SelectionBar|Settings/[A-Za-z]*)\.qml$|^quickshell/Widgets/D(Menu|ListMotion|ExpandedRail|KeySequenceField|InstanceRow|SortHeaderCell|ScrollingText|PlayingBars|RatingBar)\.qml$|^dux-qml-common$|^quickshell/Common/(Theme|PlayerMetrics|ArtColors)\.qml$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$
snappy|SERVER=1|^quickshell/Modules/((MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|BrowseList|DetailLayout|NowPlaying[A-Za-z]*|FullView[A-Za-z]*|[A-Za-z]*Page|[A-Za-z]*Dialog|MediaMenu|ItemMenu|MediaTile|MediaRow)\.qml$|^quickshell/Services/(Playlist|Settings|Catalog)Service\.qml$|^quickshell/Services/CacheService\.qml$
scroll||^quickshell/Modules/([A-Za-z]*Page|PageScroll|TrackList|BrowseList|DetailLayout|DetailTop)\.qml$|^quickshell/Common/WheelInput\.js$
navigation||^quickshell/Modules/(Router|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|PageEditor|BrowseList)\.qml$|^quickshell/Common/EditSnapshot\.js$
stacks||^quickshell/Modules/(MediaArt|MediaTile|MediaRow|AlbumArt|PlaylistCover)\.qml$|^quickshell/Services/Catalog\.js$|^quickshell/Common/(PlayerMetrics|Phrases)\.qml$|^quickshell/Shaders/(frag/cover\.frag|qsb/cover\.frag\.qsb)$|^core/internal/source/local/(local|tags)\.go$
switch||^quickshell/Modules/(Router|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|BrowsePage|BrowseList|HomePage|PageScroll|MediaTile|MediaArt|AlbumArt|MediaRow|TrackRow|TrackList|ScopedSearch)\.qml$|^quickshell/Services/Catalog(Service\.qml|\.js)$|^quickshell/Widgets/DExpandedRail\.qml$|^dux-qml-common$
player||^quickshell/Modules/(MediaSeekbar|NowPlayingBar|FloatingPlayer|FloatingFill|NowPlayingElement|NowPlayingZone|QueueList|NowPlayingView|FullView[A-Za-z]*|PlayerArt|MediaSubtitle|ArtistLinks|PaneSwap|LyricsLine|LyricsView|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|Router|SidePanel)\.qml$|^quickshell/Common/(Layouts|PlayerFill|Overflow|FloatingFit|AutoPanel)\.js$|^quickshell/Common/((UiConfig|UiLabels)|PlayerMetrics)\.qml$|^quickshell/Services/(PlayerService|MotionPace)\.qml$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$|^quickshell/Common/Selection\.(qml|js)$|^quickshell/Modules/OnDemand\.qml$|^quickshell/Modules/(PositionHold|PacedMotion|LinkText|RatingStars)\.qml$|^quickshell/Common/(Format|SeekTrack|Template)\.js$|^quickshell/Services/PositionClock\.js$|^core/internal/player/(player|ahead|backend|continue|events|feed|loading|options|plays|queueedit|seek|sleep|start|status|transport|volume)\.go$
playlistorder|SERVER=1|^quickshell/Modules/(PlaylistPage|QueueList|TrackList|TrackRow|TrackMenu|ItemMenu)\.qml$|^quickshell/Common/PlayerMetrics\.qml$|^quickshell/Services/(Playlist|Catalog)Service\.qml$|^quickshell/Services/(Catalog|PlaylistEdits)\.js$|^dux-qml-common$|^quickshell/Common/Selection\.(qml|js)$|^quickshell/Modules/TrackDropArea\.qml$|^quickshell/Modules/PlaylistDrag\.qml$
pages|SERVER=1|^quickshell/Modules/(MediaTile|Shelf|ShelfHeader|SeeAllTile|SpeedDialShelf|GenreChipsShelf|PageTint|AlbumPage|ArtistPage|PlaylistPage|DetailHero|BrowsePage|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|HomePage|LibraryHomePage|SourcesPage|TrackList|TrackRow|RowEnd|AlbumArt|CoverDialog|BrowseList|DetailLayout|DetailTop|HistoryPage|StatisticsShelf|StatsCard|TopArtists|PlaysChart)\.qml$|^quickshell/Widgets/D(ExpandedRail|FlexibleNavigationBar)\.qml$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$|^quickshell/Modules/(LibraryBadge|TrackDropArea|SeeAllTarget|RatingStars)\.qml$
appsearch|SERVER=1|^quickshell/Modules/(SearchPage|ScopedSearch|Settings/SettingsTabs)\.qml$|^quickshell/Modules/Settings/SettingsSearch(Index)?\.js$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$|^quickshell/Common/Selection\.(qml|js)$
fullview||^quickshell/Modules/(NowPlayingView|NowPlayingZone|FullView[A-Za-z]*|PlayerArt|PaneSwap|Router|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|Settings/(NowPlayingSettings|FullViewCards|FullViewPreview|SurfaceCard|PictureCards))\.qml$|^quickshell/Common/(Layouts\.js|((UiConfig|UiLabels)|PlayerMetrics)\.qml)$|^quickshell/Widgets/DMenu\.qml$|^quickshell/Common/LayoutMigrations\.js$|^quickshell/Common/ArtColors\.qml$|^quickshell/Modules/QueueList\.qml$
mini||^quickshell/Modules/(Mini[A-Za-z]*|PlaylistPickList|AddToPlaylistDialog|DisconnectedState|DuplicatesDialog|Snackbar)\.qml$|^quickshell/(shell|Modules/(MainWindow|WindowShortcuts))\.qml$|^core/internal/(window/window|ipc/app)\.go$
keys||^quickshell/Modules/(NowPlayingElement|VolumePanel|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|NowPlayingView|FullViewSide|Settings/SettingsView|BrowseList|PageEditor|EscapeLayer|[A-Za-z]*Dialog|[A-Za-z]*Sheet|SearchBox|ScopedSearch|SearchPage)\.qml$|^quickshell/Common/EscapeStack\.js$|^quickshell/Widgets/|^quickshell/Modules/MediaVolumeSlider\.qml$|^quickshell/Common/Shortcuts\.(js|qml)$|^quickshell/Modules/Settings/(GeneralPage|ShortcutsPage)\.qml$
downloads|SERVER=1|^quickshell/Modules/Settings/(DownloadsSettings|DownloadedTracks|OfflineRuleDialog|OfflineItemPicker|SaveRuleDialog|SectionAddButton|SettingsEmptyRow)\.qml$|^quickshell/Services/(Save|Transfer|Files)Service\.qml$|^quickshell/Modules/PathPicker\.qml$|^core/internal/(cache|saverules|transfer)/|^quickshell/Services/CacheWatch\.qml$|^quickshell/Services/Rules\.js$|^quickshell/Services/CacheService\.qml$
download|SERVER=1|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|TransferMark|MediaMenu|ItemMenu|TrackMenu|RowEnd|PlayButtons|AlbumPage|ArtistPage|PlaylistPage|Snackbar|Router)\.qml$|^quickshell/Services/Transfer(Service\.qml|Watch\.qml|\.js)$|^quickshell/Services/SaveService\.qml$|^quickshell/Services/CacheWatch\.qml$|^quickshell/Modules/SavePicker\.qml$|^quickshell/Services/CacheService\.qml$
library|SERVER=1|^quickshell/Modules/(SourcesPage|PageFab|Snackbar)\.qml$|^quickshell/Modules/Settings/(LibrariesSettings|LibraryPage|LibraryDialog|LibraryServerDialog|ServerSignIn|SectionAddButton|SettingsEmptyRow)\.qml$|^quickshell/Services/FilesService\.qml$|^quickshell/Modules/PathPicker\.qml$|^quickshell/Services/CatalogService\.qml$|^core/internal/ipc/library\.go$|^core/internal/source/conflicts\.go$|^quickshell/Services/Replies\.js$|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update|rescan|fingerprint)\.go$
clearsync|SERVER=1|^scripts/headless/(clearsync\.sh|fakesubsonic\.py)$|^quickshell/(Modules/Settings/LibraryPage|Services/(Catalog|Player)Service)\.qml$|^core/internal/ipc/library\.go$|^core/internal/library/(catalog|catalog_store|manager|scan)\.go$|^core/internal/cache/(cover|sync)\.go$
servers|SERVER=1|^scripts/headless/(servers\.sh|fakesubsonic\.py)$|^quickshell/Modules/Settings/(ConnectionCard|ConnectionDialog|ServerSignIn|LibraryPage|OnlineSettings|PrivacyCards)\.qml$|^quickshell/Modules/ContinueCard\.qml$|^core/internal/(reach|queuesync|link)/|^core/internal/player/reconnect\.go$
servererrors|SERVER=1|^scripts/headless/(servererrors\.sh|fakesubsonic\.py)$|^core/internal/source/(media|emptied)\.go$|^core/internal/source/(subsonic|jellyfin)/reply\.go$|^core/internal/transfer/(media|download)\.go$|^core/internal/cache/broken\.go$|^core/internal/holdoff/holdoff\.go$|^quickshell/Modules/PlaylistPage\.qml$|^core/internal/library/(reply|empty)\.go$|^core/internal/player/asked\.go$|^quickshell/Common/NoticeQueue\.js$|^quickshell/Modules/(Router|Snackbar)\.qml$
addserver|SERVER=1|^quickshell/Modules/Settings/(LibraryDialog|ServerSignIn)\.qml$|^core/internal/source/(jellyfin|subsonic)/|^core/internal/source/conflicts\.go$|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update)\.go$
ytmusic|YTM=1|^core/internal/source/ytmusic/|^core/internal/(browsersession|saverules|remux)/|^quickshell/Modules/(SearchPage|TileRow|ExplorePage|TagSection|AlbumPage|ArtistPage|PlaylistPage|TrackMenu|ItemMenu|MediaMenu|MediaTile|Shelf|AddShelfSheet)\.qml$|^quickshell/Modules/Settings/(SessionSignIn|LibraryDialog|PagesOffer|DownloadsSettings|SaveRuleDialog)\.qml$|^quickshell/Services/(OnlineCatalog|Playlist|Save)Service\.qml$|^dux-qml-common$|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|MediaMenu|TrackMenu)\.qml$|^quickshell/Services/Transfer(Service\.qml|Watch\.qml|\.js)$|^quickshell/Services/SaveService\.qml$
setup|YTM=1|^quickshell/Modules/Setup/|^quickshell/Modules/(Router|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost))\.qml$|^quickshell/Common/(Setup|Layouts)\.js$|^quickshell/Common/(UiConfig|UiLabels)\.qml$|^quickshell/Modules/(PinTargetSheet|AddShelfSheet|PickerSheet)\.qml$|^quickshell/Modules/Settings/(LibraryDialog|LibraryKindCards|PagesOffer|ServiceTag|ComponentRow|SeedSwatches|ThemeCards|CoverColorRow|SectionAddButton|SettingsEmptyRow|OnlineChoices|PrivacyCards|HideAIRow|TitleBarsRow|WindowLayoutRow)\.qml$|^quickshell/Services/FilesService\.qml$|^quickshell/Widgets/(DStepper|DInstanceRow)\.qml$|^core/cmd/dmusic/register_system\.go$|^quickshell/Common/LayoutMigrations\.js$
setupscroll||^quickshell/Modules/Setup/|^quickshell/Modules/PageScroll\.qml$
ytmsetup|YTM=1|^quickshell/Modules/(HomePage|ServiceSetupCard|Shelf|ShelfHeader)\.qml$|^quickshell/Modules/Settings/(LibraryDialog|SessionSignIn|PagesOffer)\.qml$|^quickshell/Services/OnlineCatalogService\.qml$|^dux-qml-common$|^core/internal/browsersession/|^core/internal/ipc/signin\.go$|^quickshell/Common/SignIn\.js$|^quickshell/Modules/Settings/(CommandBox|SignInBadge)\.qml$|^core/internal/ipc/signinwindow\.go$|^scripts/headless/fakebrowser\.py$
ytmflatpak|YTM=1 FLATPAK_ID=io.github.conava.DuxMusic|^quickshell/Modules/Settings/(SessionSignIn|BrowserAccessDialog)\.qml$|^core/internal/browsersession/window\.go$|^quickshell/Common/SignIn\.js$|^quickshell/Modules/Settings/(CommandBox|SignInBadge)\.qml$|^core/internal/ipc/signinwindow\.go$|^scripts/headless/fakebrowser\.py$
ytmkeep|YTM=1|^core/internal/library/renew\.go$|^core/cmd/dmusic/daemon\.go$|^core/internal/source/ytmusic/(source\.go|innertube/client\.go|stream/(stale|resolver|ytdlp)\.go)$|^core/internal/ipc/signin\.go$
ytmaccounts|YTM=1|^core/internal/source/ytmusic/(accounts\.go|source\.go|innertube/(accounts|client)\.go)$|^core/internal/ipc/signin\.go$|^core/cmd/dmusic/register_(cache|save)\.go$|^quickshell/Modules/Settings/(Account(Row|Choices)|SessionSignIn|LibraryPage)\.qml$|^quickshell/Modules/(Shelf|LibraryHomePage|ExplorePage|ServiceShelfPage)\.qml$|^quickshell/Services/(Online)?CatalogService\.qml$|^scripts/headless/fakeytmusic\.py$|^quickshell/Common/SignIn\.js$|^quickshell/Modules/Settings/(CommandBox|SignInBadge)\.qml$|^core/internal/ipc/signinwindow\.go$|^scripts/headless/fakebrowser\.py$|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update|catalog|catalog_store|follows)\.go$
instant|SERVER=1 YTM=1|^quickshell/Modules/(Router|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|PageShell|DetailHero|SkeletonRows|SkeletonShelf|AlbumPage|ArtistPage|PlaylistPage|BrowsePage|BrowseList|LibraryRow|LibraryHomePage|MediaTile|MediaRow|MediaSubtitle|TrackMenu|ItemMenu|MediaMenu|ArtistLinks)\.qml$|^quickshell/Services/(OnlineCatalogService|PlaylistService)\.qml$|^scripts/headless/instant\.sh$|^quickshell/Modules/SkeletonBlock\.qml$
copies|SERVER=1 YTM=1|^scripts/headless/copies\.sh$|^core/internal/library/(copies|streams)\.go$|^core/internal/player/(entry|loading)\.go$|^quickshell/Modules/TrackMenu\.qml$|^quickshell/Widgets/DMenu\.qml$
together|SERVER=1 YTM=1|^scripts/headless/together\.sh$|^core/internal/(match|playlists|backup)/|^core/internal/library/(copies|streams|backup)\.go$|^core/internal/history/(blocks|record)\.go$|^core/internal/settings/equalizer\.go$|^quickshell/Services/(ImportService|BlockService|BackupService)\.qml$
ytmpages|YTM=1|^quickshell/Modules/(ServiceShelfPage|Shelf|BrowsePage|BrowseList|DetailLayout|ShelfHeader|HomePage|CatalogSearchPage|ArtistPage|ArtistSongsPage|ArtistReleasesPage|ArtistSortButton|SeeAllTile|LibraryHomePage|LibraryRow|ExploreTags|ServiceSetupCard|TagSection|FavoriteButton|AlbumPage|PlaylistPage|(MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|Router)\.qml$|^quickshell/Modules/Settings/(LibraryPage|LibrariesSettings)\.qml$|^quickshell/Common/(UiConfig|UiLabels)\.qml$|^quickshell/Services/((OnlineCatalog|Catalog|Playlist)Service\.qml|Catalog\.js)$|^core/internal/source/ytmusic/|^core/internal/ipc/catalog\.go$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$|^quickshell/Modules/LoadingIndicator\.qml$|^quickshell/Modules/(TagChip|SeeAllTarget|SkeletonBlock)\.qml$|^quickshell/Services/(Releases|Blocked)\.js$
artistpic|YTM=1|^quickshell/Modules/(ArtistPage|AlbumArt)\.qml$|^core/internal/source/ytmusic/(cover\.go|artistimage\.go|innertube/items\.go)$|^core/internal/artists/service\.go$|^core/internal/library/pictures\.go$
sharing|YTM=1|^quickshell/Modules/(DuplicatesDialog|PlaylistSharingDialog|AddToPlaylistDialog|MediaMenu|MainWindow)\.qml$|^quickshell/Services/PlaylistService\.qml$|^core/internal/source/ytmusic/writer\.go$|^core/internal/ipc/(duplicates|library)\.go$
playlistimport|SERVER=1 YTM=1|^quickshell/Modules/(Import[A-Za-z]*|Folder[A-Za-z]*|PlaylistDrag|BrowseList|BrowsePage|MediaMenu)\.qml$|^quickshell/Services/(Import|Playlist)Service\.qml$|^core/internal/(match|playlists)/|^core/cmd/dmusic/register_playlists\.go$
ytmplaylistpages|YTM=1|^quickshell/Modules/PlaylistPage\.qml$|^quickshell/Services/(PlaylistService\.qml|OnlineCatalogService\.qml|Catalog\.js)$|^core/internal/source/ytmusic/playlists\.go$|^core/internal/ipc/(catalog|library)\.go$
ytmanon|YTM=1|^core/internal/source/ytmusic/|^core/internal/ipc/(library|signin)\.go$|^core/internal/(cache/(rules|state)\.go$|saverules/|transfer/)|^core/internal/source/items\.go$|^quickshell/Modules/(HomePage|LibraryHomePage|BrowsePage|Shelf|ServiceSetupCard|ArtistPage|AlbumPage|Router)\.qml$|^quickshell/Modules/Settings/(SessionSignIn|LibraryDialog|LibraryPage|LibrariesSettings|LibraryServerDialog|PagesOffer)\.qml$|^quickshell/Modules/Setup/PagesStep\.qml$|^quickshell/Services/Catalog(Service\.qml|\.js)$|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|MediaMenu|ItemMenu|TrackMenu)\.qml$|^quickshell/Services/Transfer(Service\.qml|Watch\.qml|\.js)$|^quickshell/Services/SaveService\.qml$|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update|options|favorites|catalog)\.go$|^quickshell/Modules/SearchPage\.qml$
pick|YTM=1|^quickshell/Services/(PlayerService|OnlineCatalogService|PickGate)\.(qml|js)$|^quickshell/Modules/(MediaTile|FavoriteButton)\.qml$|^scripts/headless/fakeytmusic\.py$|^core/internal/player/(player|ahead|backend|continue|events|feed|loading|options|plays|queueedit|seek|sleep|start|status|transport|volume|refs|queue)\.go$
ytmusicdata|YTM=1|^core/internal/source/(source\.go$|ytmusic/)|^core/internal/library/(options|favorites|follows|catalog|catalog_store|writes|items|links)\.go$|^core/internal/ipc/(catalog|library|pageshape|favorite|app)\.go$|^core/internal/cache/rules\.go$|^core/internal/saverules/scope\.go$|^core/internal/(metrolist|playlists)/|^core/cmd/dmusic/register_playlists\.go$
ytmai|YTM=1|^core/internal/source/ytmusic/|^core/internal/library/options\.go$|^core/internal/ipc/library\.go$|^quickshell/Modules/Settings/(HideAIRow|LibraryPage|PagesOffer|PrivacyCards|SettingsRow)\.qml$|^quickshell/Modules/Settings/HideAIText\.js$|^quickshell/Modules/(ArtistPage|ArtistSongsPage|ArtistReleasesPage)\.qml$|^quickshell/Modules/(SearchPage|CatalogSearchPage|ServiceShelfPage|Shelf)\.qml$|^quickshell/Services/(OnlineCatalogService|AIMarksService)\.qml$|^quickshell/Services/Catalog\.js$|^quickshell/Modules/(AIBadge|TrackRow|MediaRow|MediaTile)\.qml$|^core/internal/ipc/catalog\.go$|^scripts/headless/(ytmai\.sh|fakeytmusic\.py)$
builtin|DMUSIC_BACKEND=builtin|^core/internal/player/|^quickshell/Services/OutputService\.qml$|^quickshell/Modules/(Snackbar|DeviceButton|DeviceList|DevicePickerDialog)\.qml$|^quickshell/Modules/Settings/DevicesSettings\.qml$|^quickshell/Services/OutputWatch\.qml$|^quickshell/Modules/MediaVolumeSlider\.qml$
castdevices|CAST=1|^core/internal/cast/|^core/cmd/dmusic/register_cast\.go$|^quickshell/Modules/(DeviceButton|DeviceList|DevicePickerDialog)\.qml$|^quickshell/Services/OutputService\.qml$|^scripts/headless/fakecast\.py$
outputrestore|DMUSIC_BACKEND=builtin|^core/internal/player/(mpv|output|backend)\.go$|^core/internal/player/engine/(engine|pulse)\.go$|^core/internal/devices/(eq|pipewire)\.go$
equalizer|DMUSIC_BACKEND=builtin|^core/internal/devices/|^core/internal/settings/(equalizer|eqfile)\.go$|^core/internal/ipc/app\.go$|^core/cmd/dmusic/register_desktop\.go$|^quickshell/Modules/Settings/(EqualizerCard|EqPresetDropdown|PlaybackSettings)\.qml$|^quickshell/Services/(SettingsService|OutputService)\.qml$
sysvol|DMUSIC_BACKEND=builtin|^core/internal/sysvol/|^core/cmd/dmusic/register_volume\.go$
codecs|DMUSIC_BACKEND=builtin|^core/internal/player/engine/|^core/internal/container/|^core/internal/source/local/(tags|container|details)\.go$
large||^core/internal/library/(paging|store|search)\.go$|^quickshell/Services/Catalog(Service\.qml|\.js)$|^quickshell/Modules/TrackList\.qml$
tracklist||^quickshell/Modules/(PageHeader|SearchBox|ScopedSearch|TrackList|BrowsePage|BrowseList|SearchPage)\.qml$|^quickshell/Common/RowModel\.qml$|^quickshell/Modules/TrackList\.qml$|^quickshell/Common/(ColumnDrag|Layouts)\.js$|^quickshell/Modules/(TrackList|TrackRow|TrackSortButton|TrackListHeaderRow|RowEnd|BrowsePage|BrowseList|PlaylistPage)\.qml$|^quickshell/Common/(Layouts\.js|(UiConfig|UiLabels)\.qml)$
corners||^quickshell/Modules/Settings/|^quickshell/scripts/settings_index\.py$|^quickshell/Modules/(OnDemand|KeptLoader)\.qml$|^quickshell/Modules/Settings/SettingsSection\.qml$|^quickshell/Modules/SectionLabel\.qml$
settingsinline||^quickshell/(shell|Modules/((MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|EscapeLayer|Settings/(SettingsView|SettingsWindow|GeneralSettings)))\.qml$
cursors||^quickshell/Modules/((MainWindow|NavRail|WindowShortcuts|PageHost|SidePanelHost)|KaraokeView|KaraokeStage|Settings/SettingsView|Snackbar|PressWatch|SelectionBar|EscapeLayer|FloatingPlayer|FloatingFill)\.qml$|^quickshell/Widgets/DArtShape\.qml$
links|YTM=1|^quickshell/Modules/(SearchPopup|SearchBox|ScopedSearch|Router|TrackMenu|MediaMenu)\.qml$|^quickshell/Services/(SearchService\.qml|SearchPopup\.js)$|^core/internal/(searches/|ipc/(links|search)\.go$|source/ytmusic/sharelinks\.go$)|^core/cmd/dmusic/register_links\.go$
home|YTM=1|^quickshell/Modules/(HomePage|Shelf|ShelfOutline|ShelfEditFrame|GenreChipsShelf|AlbumArt|ServiceSetupCard|TrackRow|MediaTile|StatisticsShelf|StatsCard|TopArtists|PlaysChart|ServiceShelfPage|PageHost|PressWatch)\.qml$|^quickshell/Common/Layouts\.js$|^core/internal/library/recent\.go$
refresh|YTM=1|^quickshell/Modules/(HomePage|LibraryHomePage|Shelf)\.qml$|^quickshell/Services/(RefreshService\.qml|Refresh\.js|RecommendationService\.qml|OnlineCatalogService\.qml)$|^core/internal/recommend/|^core/internal/source/ytmusic/(shelves|discovery)\.go$
recommend|YTM=1|^quickshell/Services/(OnlineServices|RecommendationService|Suggestions|Recommend)\.(qml|js)$|^quickshell/Modules/OnlineNotice\.qml$|^quickshell/Modules/Settings/(Online[A-Za-z]*|PrivacyCards|BlockedCard|IntegrationsSettings|LyricsSettings)\.qml$|^quickshell/Modules/Setup/OnlineStep\.qml$|^core/internal/(recommend|similarartists)/|^core/internal/ipc/services\.go$|^core/cmd/dmusic/register_recommend\.go$
suggestions|YTM=1|^quickshell/Services/(SuggestionService\.qml|Suggestions\.js)$|^quickshell/shell\.qml$|^quickshell/Modules/(SeenArea|MainWindow|PageScroll|Shelf|TileRow|MediaTile|MediaMenu|TrackMenu|TrackRow|QueueList|Router|ServiceShelfPage|ExplorePage)\.qml$|^core/internal/history/suggestions\.go$|^quickshell/Modules/(BlockMark|ItemMenu|Settings/BlockedCard)\.qml$|^quickshell/Services/(Blocked\.js|BlockService\.qml)$|^core/internal/(history|recommend)/blocks\.go$|^core/cmd/dmusic/register_block\.go$
menus||^quickshell/Modules/(MediaTile|MediaMenu|ItemMenu|MediaRow)\.qml$|^quickshell/Widgets/DMenu\.qml$
startup||^quickshell/Modules/Router\.qml$|^quickshell/Modules/Settings/PagesSettings\.qml$|^quickshell/Common/((UiConfig|UiLabels)\.qml|NavLayout\.js)$|^quickshell/Common/SettingsData\.qml$
stats||^quickshell/Modules/(StatisticsPage|StatisticsShelf|StatsCard|TopArtists|PlaysChart|HistoryPage|RecordingOff)\.qml$|^quickshell/Services/(StatsService|StatsWatch)\.qml$|^quickshell/Services/StatRanges\.js$|^core/internal/history/|^core/cmd/dmusic/register_history\.go$|^core/internal/ipc/bus\.go$
appearance||^quickshell/(Common/(Scheme\.js|StockTheme\.js|StyleSource\.qml|SettingsData\.qml|ArtColors\.qml)|Modules/Settings/(AppearanceSettings|GeneralSettings|SeedSwatches|ThemeCards|TitleBarsRow|WindowLayoutRow)\.qml)$|^quickshell/Modules/Settings/SettingsSection\.qml$|^quickshell/Common/(CustomTheme\.js|ShellStyleSource\.qml)$|^quickshell/Services/PortalService\.qml$
german|SERVER=1|^quickshell/translations/|^quickshell/Common/I18n\.qml$|^quickshell/Modules/Settings/GeneralSettings\.qml$
backup||^quickshell/(Modules/Settings/(GeneralSettings|RestoreDialog)\.qml|Services/(BackupService\.qml|Backup\.js))$|^core/internal/backup/|^core/cmd/dmusic/register_backup\.go$|^core/internal/library/backup\.go$
karaoke||^quickshell/Modules/(Karaoke[A-Za-z]*|Lyrics[A-Za-z]*|FullViewPanes|NowPlayingView|Router)\.qml$|^quickshell/Common/(Karaoke|LyricsModel)\.js$|^quickshell/Services/LyricsController\.qml$|^scripts/headless/lyricsfixture\.sh$|^quickshell/Modules/LoadingIndicator\.qml$|^quickshell/Shaders/(frag/lyrics_fill\.frag|qsb/lyrics_fill\.frag\.qsb)$
latinlyrics||^core/internal/lyrics/(latin/|embedded\.go$)|^core/internal/source/local/lyrics\.go$|^quickshell/Modules/(LyricsLine|LyricsView)\.qml$|^quickshell/Common/LyricsModel\.js$
lyrics||^quickshell/Modules/(Lyrics[A-Za-z]*|PacedMotion|NowPlayingView|FullView[A-Za-z]*|PaneSwap)\.qml$|^quickshell/Services/(LyricsController|MotionPace)\.qml$|^quickshell/Common/LyricsModel\.js$|^scripts/headless/lyricsfixture\.sh$|^core/internal/lyrics/|^quickshell/Modules/LoadingIndicator\.qml$|^quickshell/Shaders/(frag/lyrics_fill\.frag|qsb/lyrics_fill\.frag\.qsb)$
refused|YTM=1|^core/internal/player/(queue|ahead|loading|goon|continue|feed|events|reconnect|blocked)\.go$|^core/internal/library/streams\.go$|^core/internal/source/ytmusic/stream/refusal\.go$|^quickshell/Services/PlayerService\.qml$|^scripts/headless/refused\.sh$
pressplay||^quickshell/Modules/(NowPlaying[A-Za-z]*|FullView[A-Za-z]*)\.qml$|^quickshell/Common/(Theme|PlayerMetrics)\.qml$|^dux-qml-common$
reorder||^quickshell/Modules/Settings/(PagesSettings|NavStyleCards|PictureCards|PictureChoiceRow)\.qml$|^quickshell/Common/NavLayout\.js$|^quickshell/Widgets/D(InstanceRow|BrandIcon)\.qml$|^dux-qml-common$|^quickshell/Common/SettingsMetrics\.qml$
restart|YTM=1|^core/cmd/dmusic/(restart|daemon|commands)\.go$|^core/internal/devices/|^core/internal/window/window\.go$|^core/internal/ipc/server\.go$|^core/internal/player/(player|ahead|backend|continue|events|feed|loading|options|plays|queueedit|seek|sleep|start|status|transport|volume|output)\.go$
sorting||^quickshell/Modules/(BrowseList|BrowsePage|TrackSortButton|TrackListHeaderRow)\.qml$
smoke||^core/internal/window/window\.go$|^core/cmd/dmusic/qs\.go$|^core/internal/qtruntimeembed/|^core/Makefile$|^dux-qt-runtime$|^quickshell/Services/(DaemonBridge|Log|WindowRuleService)\.qml$|^quickshell/Common/(I18n|Paths)\.qml$
'
# the scenarios with a "# headless-timing" line measure frame gaps and click timing, which a loaded machine fails:
# they run apart, after the others and one at a time (run.sh also gives them every machine-wide session slot)
ALONE=" $(cd "$here" && grep -l '^# headless-timing' ./*.sh | sed 's|^\./||; s|\.sh$||' | tr '\n' ' ')"
# scenario|legs: feel as three sessions at once instead of one that takes 6 minutes
SHARDS='
feel|tabs dialog speed hidden floating
feel|idle pages shelf bars
feel|trackchange press menu rail queue
'
# a change here runs every scenario
HARNESS='^scripts/headless/(run\.sh|session\.sh|lib\.sh|slots\.sh|outputs\.sh|timing\.sh|audio\.sh|sweep\.sh|fakesubsonic\.py|fakeytmusic\.py|ptr\.c|vp\.xml)$'
# UI code no row names runs one scenario that loads the whole window and fails on QML errors
FALLBACK_RE='^quickshell/(Modules|Widgets|Common|Services|Shaders)/|^quickshell/shell\.qml$'
FALLBACK=home
# the quick set, picked for the bugs they notice per second
QUICK="smoke playlistorder editing tracklist"

rows=()
while IFS= read -r line; do [ -n "$line" ] && rows+=("$line"); done <<<"$TABLE"
names=()
for r in "${rows[@]}"; do names+=("${r%%|*}"); done

declare -A why=()
picked=()
add() { # scenario, file
    [ -n "${why[$1]:-}" ] || picked+=("$1")
    why[$1]+="${why[$1]:+, }$2"
}

pick_affected() {
    local base=${1:-$(git -C "$repo" merge-base HEAD origin/master 2>/dev/null || echo HEAD)} f r s env res hit uncovered=
    local files
    files=$( (git -C "$repo" diff --name-only "$base"; git -C "$repo" ls-files -o --exclude-standard) | sort -u)
    while IFS= read -r f; do
        [ -n "$f" ] || continue
        hit=
        if [[ $f =~ $HARNESS ]]; then
            for s in "${names[@]}"; do add "$s" "$f"; done
            continue
        fi
        for r in "${rows[@]}"; do
            IFS='|' read -r s env res <<<"$r"
            if [[ $f == "scripts/headless/$s.sh" ]] || [[ $f =~ $res ]]; then add "$s" "$f"; hit=1; fi
        done
        [ -n "$hit" ] && continue
        if [[ $f =~ $FALLBACK_RE ]]; then add "$FALLBACK" "$f"; continue; fi
        case $f in *.md | docs/* | LICENSE* | quickshell/translations/* | quickshell/tests/* | */*_test.go | Makefile | scripts/headless/*) ;; *) uncovered+="$f " ;; esac
    done <<<"$files"
    [ -n "$uncovered" ] && echo "no scenario covers: $uncovered"
    if [ ${#picked[@]} = 0 ]; then echo "no scenario to run"; exit 0; fi
    echo "scenarios picked (changes since ${base:0:10}):"
    for s in "${picked[@]}"; do echo "  $s: $(cut -d, -f1-3 <<<"${why[$s]}")$([ "$(tr -cd , <<<"${why[$s]}" | wc -c)" -ge 3 ] && echo ', ...')"; done
}

# rows: every file of the UI has a row, so a change to it picks a scenario
check_rows() {
    local f r s env res missing=0
    while IFS= read -r f; do
        for r in "${rows[@]}"; do
            IFS='|' read -r s env res <<<"$r"
            [[ $f =~ $res ]] && continue 2
        done
        echo "no scenario row covers $f (scripts/headless/sweep.sh)"
        missing=1
    done < <(cd "$repo" && find quickshell -type f ! -path 'quickshell/tests/*' ! -path 'quickshell/translations/*' \
        ! -path 'quickshell/scripts/*' ! -name '.*' ! -name '*.md' | sort)
    return $missing
}

case "${1:-}" in
quick) read -ra picked <<<"$QUICK" ;;
all) picked=("${names[@]}") ;;
affected) pick_affected "${2:-}" ;;
rows) check_rows; exit ;;
*) echo "usage: sweep.sh quick | affected [base] | all | rows"; exit 2 ;;
esac

[ -n "${DRY:-}" ] && exit 0
jobs=${JOBS:-4}
. "$here/outputs.sh"
sweeps="$(output_root)/$(basename "$repo")/sweeps"
results="$sweeps/$(date +%Y%m%d-%H%M%S)-$$"
mkdir -p "$results/scripts" && proc_id $$ >"$results/$MARK" || exit 1
# every run of this sweep uses the scripts as they are now
cp -a "$here/." "$results/scripts/"
# a long scenario runs as several sessions at once, each with its share of the legs (FEEL_LEGS selects them)
declare -A shard_env=()
runs=()
for s in "${picked[@]}"; do
    n=0
    while IFS='|' read -r name legs; do
        [ "$name" = "$s" ] || continue
        n=$((n + 1))
        runs+=("$s-$n")
        shard_env["$s-$n"]="FEEL_LEGS=$legs"
    done <<<"$SHARDS"
    [ "$n" = 0 ] && runs+=("$s")
done
base() { if [ -n "${shard_env[$1]:-}" ]; then echo "${1%-*}"; else echo "$1"; fi; }
runone() { # run name: a scenario, or a scenario's shard as NAME-N
    local r=$1 s env=() row start rc
    s=$(base "$r")
    for row in "${rows[@]}"; do [ "${row%%|*}" = "$s" ] && read -ra env <<<"$(cut -d'|' -f2 <<<"$row")"; done
    [ -n "${shard_env[$r]:-}" ] && env+=("${shard_env[$r]}")
    start=$SECONDS
    env HEADLESS_REPO="$repo" "${env[@]}" "$results/scripts/run.sh" "$results/scripts/$s.sh" >"$results/$r.log" 2>&1
    rc=$?
    printf '%s %s %s\n' "$rc" "$((SECONDS - start))" "$(sed -n 's/^output: //p' "$results/$r.log" | tail -1)" >"$results/$r.res"
}
for r in "${runs[@]}"; do
    case "$ALONE" in *" $(base "$r") "*) continue ;; esac
    while [ "$(jobs -rp | wc -l)" -ge "$jobs" ]; do wait -n; done
    runone "$r" &
done
wait
for r in "${runs[@]}"; do
    case "$ALONE" in *" $(base "$r") "*) runone "$r" ;; esac
done
rm -rf "$results/scripts"
# the last 5 sweeps' logs stay
n=0
while IFS= read -r d; do
    [ -f "$d/$MARK" ] || continue
    n=$((n + 1))
    if [ "$n" -gt 5 ] && [ ! -e "$d/keep" ] && ! owner_alive "$d/$MARK"; then rm -rf "$d"; fi
done < <(find "$sweeps" -mindepth 1 -maxdepth 1 -type d | sort -r)

fail=0
printf '\n%-12s %-6s %5s  %s\n' scenario result secs output
for r in "${runs[@]}"; do
    read -r rc secs out <"$results/$r.res"
    res=ok
    [ "$rc" = 0 ] || { res=FAIL; fail=1; }
    printf '%-12s %-6s %5s  %s\n' "$r" "$res" "$secs" "${out:-(see $results/$r.log)}"
done
echo "logs: $results"
exit $fail
}
