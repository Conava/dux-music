#!/usr/bin/env bash
# Runs headless scenarios, several at a time. usage: sweep.sh all | affected [base]
# all: every scenario in the table below, JOBS at a time (default 4).
# affected: the scenarios whose row matches a file changed since BASE (default: the merge-base with origin/master),
# counting uncommitted and untracked files.
# DRY=1 only prints the pick.
# GAP_MAX, SEEN_MAX, DELAY and SETTLE reach the scenarios; the frame gap limits fail on a machine that is busy with other work.
# JOBS_MAX (default 4) caps the sessions running on the machine at once, summed over every sweep and run (run.sh
# queues for a slot), so a second sweep waits instead of loading the first. HEADLESS_PROFILE=1 prints where each run's
# seconds went.
# Each run is its own session: private runtime dir, D-Bus, compositors, helper build and output. The only thing
# runs share is the dmusic-dev binary, which the make target builds once before the first starts.
set -u
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)

# scenario | environment | ERE over changed paths: the code it covers (each script's header says what it checks); slowest first
TABLE='
navstyles||^quickshell/Common/(NavFit|NavLayout|UiConfig|SettingsData)\.(js|qml)$|^quickshell/Modules/(MainWindow|Router|PageHeader|PageScroll|FloatingPlayer|FloatingFill|NowPlayingBar)\.qml$|^quickshell/Widgets/D(FlexibleNavigationBar|ExpandedRail|BrandIcon)\.qml$|^quickshell/Modules/Settings/(NavStyleCards|PagesSettings)\.qml$
navmigrate||^quickshell/Common/(Layouts\.js|SettingsData\.qml|UiConfig\.qml|NavLayout\.js)$|^quickshell/Modules/Router\.qml$
homeedit||^quickshell/Modules/(HomePage|ShelfEditFrame|AddShelfSheet|PageHeader)\.qml$
pageoptions||^quickshell/Modules/(AlbumPage|ArtistPage|PlaylistPage|PageEditor|DetailLayout|DetailTop|DetailHero|PageHeader|RowsMenusEditor|BrowseList|BrowsePage|HistoryPage|PageScroll)\.qml$|^quickshell/Common/EditSnapshot\.js$
handle||^quickshell/(Modules/(MainWindow|PageHeader|Router|Settings/(SettingsView|SettingsWindow|SettingsTabs|AppearanceSettings))|Widgets/DWindowDragZone|Common/(StyleSource|SettingsData))\.qml$|^quickshell/Common/WindowChrome\.js$
motion||^quickshell/Modules/(MainWindow|NowPlaying[A-Za-z]*|FullView[A-Za-z]*|FloatingFill|FloatingPlayer|SidePanel|PlayerArt|MediaSeekbar|QueueList)\.qml$|^quickshell/Widgets/D(ArtShape|FlexibleNavigationBar)\.qml$|^quickshell/Shaders/(frag/art_shape\.frag|qsb/art_shape\.frag\.qsb)$
feel||^quickshell/Modules/(QueueList|TrackList|AlbumArt|TextSlide|PlayerArt|FullView[A-Za-z]*|MediaSubtitle|ArtistLinks|NowPlaying[A-Za-z]*|MediaSeekbar|FloatingPlayer|FloatingFill|FavoriteButton|MainWindow|Router|SidePanel|LyricsView|LyricsLine|PageTint|AlbumPage|DetailHero|ArtistPage|PlaylistPage|StatisticsPage|Shelf|ShelfHeader|MediaTile|SpeedDialShelf|GenreChipsShelf|Snackbar|BarLyricLine|ContinueCard|ReorderRow|RowEnd|MediaRow|TrackRow|PickerSheet|BrowsePage|SearchPage|HistoryPage|PaneSwap|TrackMenu|ItemMenu|BrowseList|DetailLayout|StatisticsShelf|PlaysChart|StatsCard|TopArtists|PageEditor|RowsMenusEditor|[A-Za-z]*Dialog|Device(Button|List)|KeepButton|EmptyState|PageHeader|CountWidth|PlayButtons|SelectionBar|Settings/[A-Za-z]*)\.qml$|^quickshell/Widgets/D(Menu|ListMotion|ExpandedRail|KeySequenceField|InstanceRow|SortHeaderCell|ScrollingText|PlayingBars|RatingBar|ZoneEditor)\.qml$|^dux-qml-common$|^quickshell/Common/(Theme|PlayerMetrics|ArtColors)\.qml$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$
snappy|SERVER=1|^quickshell/Modules/(MainWindow|BrowseList|DetailLayout|NowPlaying[A-Za-z]*|FullView[A-Za-z]*|[A-Za-z]*Page|[A-Za-z]*Dialog|MediaMenu|ItemMenu|MediaTile|MediaRow)\.qml$|^quickshell/Services/(Playlist|Settings|Catalog)Service\.qml$
scroll||^quickshell/Modules/([A-Za-z]*Page|PageScroll|TrackList|BrowseList|DetailLayout|DetailTop)\.qml$|^quickshell/Common/WheelInput\.js$
navigation||^quickshell/Modules/(Router|MainWindow|PageEditor|RowsMenusEditor|BrowseList)\.qml$|^quickshell/Common/EditSnapshot\.js$
stacks||^quickshell/Modules/(MediaArt|MediaTile|MediaRow|AlbumArt|PlaylistCover)\.qml$|^quickshell/Services/Catalog\.js$|^quickshell/Common/(PlayerMetrics|Phrases)\.qml$
switch||^quickshell/Modules/(Router|MainWindow|BrowsePage|BrowseList|HomePage|PageScroll|MediaTile|MediaArt|AlbumArt|MediaRow|TrackRow|TrackList|ScopedSearch)\.qml$|^quickshell/Services/Catalog(Service\.qml|\.js)$|^quickshell/Widgets/DExpandedRail\.qml$|^dux-qml-common$
player||^quickshell/Modules/(MediaSeekbar|NowPlayingBar|FloatingPlayer|FloatingFill|NowPlayingElement|NowPlayingZone|QueueList|NowPlayingView|FullView[A-Za-z]*|PlayerArt|MediaSubtitle|ArtistLinks|PaneSwap|LyricsLine|LyricsView|MainWindow|Router|SidePanel)\.qml$|^quickshell/Common/(Layouts|PlayerFill|Overflow|FloatingFit)\.js$|^quickshell/Common/(UiConfig|PlayerMetrics)\.qml$|^quickshell/Services/PlayerService\.qml$|^core/internal/player/(player|ahead|backend|continue|events|feed|loading|options|plays|queueedit|seek|sleep|start|status|transport|volume)\.go$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$|^quickshell/Common/Selection\.(qml|js)$
playlistorder|SERVER=1|^quickshell/Modules/(PlaylistPage|TrackList|TrackRow|TrackMenu|ItemMenu)\.qml$|^quickshell/Common/PlayerMetrics\.qml$|^quickshell/Services/(Playlist|Catalog)Service\.qml$|^quickshell/Services/(Catalog|PlaylistEdits)\.js$|^dux-qml-common$|^quickshell/Common/Selection\.(qml|js)$
pages|SERVER=1|^quickshell/Modules/(MediaTile|Shelf|ShelfHeader|SeeAllTile|SpeedDialShelf|GenreChipsShelf|PageTint|AlbumPage|ArtistPage|PlaylistPage|DetailHero|BrowsePage|MainWindow|HomePage|LibraryHomePage|TrackList|TrackRow|RowEnd|AlbumArt|CoverDialog|BrowseList|DetailLayout|DetailTop|HistoryPage|StatisticsShelf|StatsCard|TopArtists|PlaysChart)\.qml$|^quickshell/Widgets/D(ExpandedRail|FlexibleNavigationBar)\.qml$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$
appsearch|SERVER=1|^quickshell/Modules/(SearchPage|ScopedSearch|Settings/SettingsTabs)\.qml$|^quickshell/Modules/Settings/SettingsSearch(Index)?\.js$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$|^quickshell/Common/Selection\.(qml|js)$
fullview||^quickshell/Modules/(NowPlayingView|NowPlayingZone|FullView[A-Za-z]*|PlayerArt|PaneSwap|Router|MainWindow|Settings/(NowPlayingSettings|FullViewCards|FullViewPreview|SurfaceCard|PictureCards))\.qml$|^quickshell/Common/(Layouts\.js|(UiConfig|PlayerMetrics)\.qml)$|^quickshell/Widgets/DMenu\.qml$
keys||^quickshell/Modules/(NowPlayingElement|VolumePanel|MainWindow|NowPlayingView|FullViewSide|Settings/SettingsView|BrowseList|PageEditor|EscapeLayer|[A-Za-z]*Dialog|[A-Za-z]*Sheet|SearchBox|ScopedSearch|SearchPage)\.qml$|^quickshell/Common/EscapeStack\.js$|^quickshell/Widgets/
downloads|SERVER=1|^quickshell/Modules/Settings/(DownloadsSettings|DownloadedTracks|OfflineRuleDialog|OfflineItemPicker|SaveRuleDialog|SectionAddButton|SettingsEmptyRow)\.qml$|^quickshell/Services/(Save|Transfer|Files)Service\.qml$|^quickshell/Modules/PathPicker\.qml$|^core/internal/(cache|saverules|transfer)/
download|SERVER=1|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|TransferMark|MediaMenu|ItemMenu|TrackMenu|RowEnd|PlayButtons|AlbumPage|ArtistPage|PlaylistPage|Snackbar|Router)\.qml$|^quickshell/Services/Transfer(Service\.qml|Watch\.qml|\.js)$|^quickshell/Services/SaveService\.qml$
library|SERVER=1|^quickshell/Modules/Settings/(LibrariesSettings|LibraryPage|LibraryDialog|LibraryServerDialog|ServerSignIn|SectionAddButton|SettingsEmptyRow)\.qml$|^quickshell/Services/FilesService\.qml$|^quickshell/Modules/PathPicker\.qml$|^quickshell/Services/CatalogService\.qml$|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update|rescan|fingerprint)\.go$|^core/internal/ipc/library\.go$|^core/internal/source/conflicts\.go$
clearsync|SERVER=1|^scripts/headless/(clearsync\.sh|fakesubsonic\.py)$|^quickshell/(Modules/Settings/LibraryPage|Services/(Catalog|Player)Service)\.qml$|^core/internal/library/(catalog|catalog_store|manager|scan)\.go$|^core/internal/cache/(cover|sync)\.go$|^core/internal/ipc/library\.go$
addserver|SERVER=1|^quickshell/Modules/Settings/(LibraryDialog|ServerSignIn)\.qml$|^core/internal/source/(jellyfin|subsonic)/|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update)\.go$|^core/internal/source/conflicts\.go$
ytmusic|YTM=1|^core/internal/source/ytmusic/|^core/internal/(browsersession|saverules|remux)/|^quickshell/Modules/(SearchPage|TileRow|ExplorePage|TagSection|AlbumPage|ArtistPage|PlaylistPage|TrackMenu|ItemMenu|MediaMenu|MediaTile|Shelf|AddShelfSheet)\.qml$|^quickshell/Modules/Settings/(SessionSignIn|LibraryDialog|PagesOffer|DownloadsSettings|SaveRuleDialog)\.qml$|^quickshell/Services/(OnlineCatalog|Playlist|Save)Service\.qml$|^dux-qml-common$|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|MediaMenu|TrackMenu)\.qml$|^quickshell/Services/Transfer(Service\.qml|Watch\.qml|\.js)$|^quickshell/Services/SaveService\.qml$
setup|YTM=1|^quickshell/Modules/Setup/|^quickshell/Modules/(Router|MainWindow)\.qml$|^quickshell/Common/(Setup|Layouts)\.js$|^quickshell/Common/UiConfig\.qml$|^quickshell/Modules/(PinTargetSheet|AddShelfSheet|PickerSheet)\.qml$|^quickshell/Modules/Settings/(LibraryDialog|LibraryKindCards|PagesOffer|ServiceTag|ComponentRow|SeedSwatches|ThemeCards|CoverColorRow|SectionAddButton|SettingsEmptyRow)\.qml$|^quickshell/Services/FilesService\.qml$|^quickshell/Widgets/(DStepper|DInstanceRow)\.qml$|^core/cmd/dmusic/register_system\.go$
ytmsetup|YTM=1|^quickshell/Modules/(HomePage|ServiceSetupCard|Shelf|ShelfHeader)\.qml$|^quickshell/Modules/Settings/(LibraryDialog|SessionSignIn|PagesOffer)\.qml$|^quickshell/Services/OnlineCatalogService\.qml$|^dux-qml-common$|^core/internal/browsersession/|^core/internal/ipc/signin\.go$|^quickshell/Common/SignIn\.js$|^quickshell/Modules/Settings/(CommandBox|SignInBadge)\.qml$|^core/internal/ipc/signinwindow\.go$|^scripts/headless/fakebrowser\.py$
ytmflatpak|YTM=1 FLATPAK_ID=io.github.conava.DuxMusic|^quickshell/Modules/Settings/(SessionSignIn|BrowserAccessDialog)\.qml$|^core/internal/browsersession/window\.go$|^quickshell/Common/SignIn\.js$|^quickshell/Modules/Settings/(CommandBox|SignInBadge)\.qml$|^core/internal/ipc/signinwindow\.go$|^scripts/headless/fakebrowser\.py$
ytmkeep|YTM=1|^core/internal/library/renew\.go$|^core/cmd/dmusic/daemon\.go$|^core/internal/source/ytmusic/(source\.go|innertube/client\.go|stream/(cookiefile|resolver|ytdlp)\.go)$|^core/internal/ipc/signin\.go$
ytmaccounts|YTM=1|^core/internal/source/ytmusic/(accounts\.go|source\.go|innertube/(accounts|client)\.go)$|^core/internal/ipc/signin\.go$|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update|catalog|catalog_store)\.go$|^core/cmd/dmusic/register_(cache|save)\.go$|^quickshell/Modules/Settings/(Account(Row|Choices)|SessionSignIn|LibraryPage)\.qml$|^quickshell/Modules/(Shelf|LibraryHomePage|ExplorePage|ServiceShelfPage)\.qml$|^quickshell/Services/(Online)?CatalogService\.qml$|^scripts/headless/fakeytmusic\.py$|^quickshell/Common/SignIn\.js$|^quickshell/Modules/Settings/(CommandBox|SignInBadge)\.qml$|^core/internal/ipc/signinwindow\.go$|^scripts/headless/fakebrowser\.py$
instant|SERVER=1 YTM=1|^quickshell/Modules/(Router|MainWindow|PageShell|DetailHero|SkeletonRows|SkeletonShelf|AlbumPage|ArtistPage|PlaylistPage|BrowsePage|BrowseList|LibraryRow|LibraryHomePage|MediaTile|MediaRow|MediaSubtitle|TrackMenu|ItemMenu|MediaMenu|ArtistLinks)\.qml$|^quickshell/Services/(OnlineCatalogService|PlaylistService)\.qml$|^scripts/headless/instant\.sh$
ytmpages|YTM=1|^quickshell/Modules/(ServiceShelfPage|Shelf|BrowsePage|BrowseList|DetailLayout|ShelfHeader|HomePage|CatalogSearchPage|ArtistPage|ArtistSongsPage|ArtistReleasesPage|ArtistSortButton|SeeAllTile|LibraryHomePage|LibraryRow|ExploreTags|ServiceSetupCard|TagSection|FavoriteButton|AlbumPage|PlaylistPage|MainWindow|Router)\.qml$|^quickshell/Modules/Settings/(LibraryPage|LibrariesSettings)\.qml$|^quickshell/Common/UiConfig\.qml$|^quickshell/Services/((OnlineCatalog|Catalog|Playlist)Service\.qml|Catalog\.js)$|^core/internal/source/ytmusic/|^core/internal/ipc/catalog\.go$|^quickshell/(Modules/(MediaArt|MediaTile|MediaRow)|Common/Phrases)\.qml$
ytmplaylistpages|YTM=1|^quickshell/Modules/PlaylistPage\.qml$|^quickshell/Services/(PlaylistService\.qml|OnlineCatalogService\.qml|Catalog\.js)$|^core/internal/source/ytmusic/playlists\.go$|^core/internal/ipc/(catalog|library)\.go$
ytmanon|YTM=1|^core/internal/source/ytmusic/|^core/internal/library/(manager|add|availability|notify|probe|reasons|scan|sessions|shuffle|streams|tracks|update|options|favorites|catalog)\.go$|^core/internal/ipc/(library|signin)\.go$|^core/internal/(cache/(rules|state)\.go$|saverules/|transfer/)|^core/internal/source/items\.go$|^quickshell/Modules/(HomePage|LibraryHomePage|BrowsePage|Shelf|ServiceSetupCard|ArtistPage|AlbumPage|Router)\.qml$|^quickshell/Modules/Settings/(SessionSignIn|LibraryDialog|LibraryPage|LibrariesSettings|LibraryServerDialog|PagesOffer)\.qml$|^quickshell/Modules/Setup/PagesStep\.qml$|^quickshell/Services/Catalog(Service\.qml|\.js)$|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|MediaMenu|ItemMenu|TrackMenu)\.qml$|^quickshell/Services/Transfer(Service\.qml|Watch\.qml|\.js)$|^quickshell/Services/SaveService\.qml$
pick|YTM=1|^quickshell/Services/(PlayerService|OnlineCatalogService|PickGate)\.(qml|js)$|^quickshell/Modules/(MediaTile|FavoriteButton)\.qml$|^core/internal/player/(player|ahead|backend|continue|events|feed|loading|options|plays|queueedit|seek|sleep|start|status|transport|volume|refs|queue)\.go$|^scripts/headless/fakeytmusic\.py$
ytmusicdata|YTM=1|^core/internal/source/(source\.go$|ytmusic/)|^core/internal/library/(options|favorites|catalog|catalog_store)\.go$|^core/internal/ipc/(catalog|library|pageshape)\.go$|^core/internal/cache/rules\.go$|^core/internal/saverules/scope\.go$
ytmai|YTM=1|^core/internal/source/ytmusic/|^core/internal/library/options\.go$|^core/internal/ipc/library\.go$|^quickshell/Modules/Settings/(HideAIRow|LibraryPage|PagesOffer|SettingsRow)\.qml$|^quickshell/Modules/Settings/HideAIText\.js$|^quickshell/Modules/(ArtistPage|ArtistSongsPage|ArtistReleasesPage)\.qml$|^quickshell/Modules/Setup/PagesStep\.qml$|^quickshell/Modules/(SearchPage|CatalogSearchPage|ServiceShelfPage|Shelf)\.qml$|^quickshell/Services/(OnlineCatalogService|AIMarksService)\.qml$|^quickshell/Services/Catalog\.js$|^quickshell/Modules/(AIBadge|TrackRow|MediaRow|MediaTile)\.qml$|^core/internal/ipc/catalog\.go$|^scripts/headless/(ytmai\.sh|fakeytmusic\.py)$
builtin|DMUSIC_BACKEND=builtin|^core/internal/player/|^quickshell/Services/OutputService\.qml$|^quickshell/Modules/(Snackbar|DeviceButton|DeviceList|DevicePickerDialog)\.qml$|^quickshell/Modules/Settings/DevicesSettings\.qml$
sysvol|DMUSIC_BACKEND=builtin|^core/internal/sysvol/|^core/cmd/dmusic/register_volume\.go$
codecs|DMUSIC_BACKEND=builtin|^core/internal/player/engine/|^core/internal/container/|^core/internal/source/local/(tags|container|details)\.go$
typing||^quickshell/Modules/(PageHeader|SearchBox|ScopedSearch|TrackList|BrowsePage|BrowseList|SearchPage)\.qml$|^quickshell/Common/RowModel\.qml$
corners||^quickshell/Modules/Settings/|^quickshell/scripts/settings_index\.py$
settingsinline||^quickshell/(shell|Modules/(MainWindow|EscapeLayer|Settings/(SettingsView|SettingsWindow|GeneralSettings)))\.qml$
cursors||^quickshell/Modules/(MainWindow|KaraokeView|KaraokeStage|Settings/SettingsView|Snackbar|SelectionBar|EscapeLayer|FloatingPlayer|FloatingFill)\.qml$|^quickshell/Widgets/DArtShape\.qml$
columns||^quickshell/Modules/TrackList\.qml$|^quickshell/Common/(ColumnDrag|Layouts)\.js$
narrowsort||^quickshell/Modules/(TrackList|TrackRow|TrackSortButton|TrackListHeaderRow|RowEnd|BrowsePage|BrowseList|PlaylistPage)\.qml$|^quickshell/Common/(Layouts\.js|UiConfig\.qml)$
home|YTM=1|^quickshell/Modules/(HomePage|Shelf|ServiceSetupCard|TrackRow|MediaTile|StatisticsShelf|StatsCard|TopArtists|PlaysChart)\.qml$|^quickshell/Common/Layouts\.js$
menus||^quickshell/Modules/(MediaTile|MediaMenu|ItemMenu|MediaRow)\.qml$|^quickshell/Widgets/DMenu\.qml$
startup||^quickshell/Modules/Router\.qml$|^quickshell/Modules/Settings/PagesSettings\.qml$|^quickshell/Common/(UiConfig\.qml|NavLayout\.js)$|^quickshell/Common/SettingsData\.qml$
stats||^quickshell/Modules/(StatisticsPage|StatisticsShelf|StatsCard|TopArtists|PlaysChart)\.qml$|^quickshell/Services/(StatsService|StatsWatch)\.qml$|^quickshell/Services/StatRanges\.js$|^core/internal/history/
appearance||^quickshell/(Common/(Scheme\.js|StockTheme\.js|StyleSource\.qml|SettingsData\.qml|ArtColors\.qml)|Modules/Settings/(AppearanceSettings|GeneralSettings|SeedSwatches|ThemeCards)\.qml)$
karaoke||^quickshell/Modules/(Karaoke[A-Za-z]*|Lyrics[A-Za-z]*|FullViewPanes|NowPlayingView|Router)\.qml$|^quickshell/Common/(Karaoke|LyricsModel)\.js$|^quickshell/Services/LyricsController\.qml$|^scripts/headless/lyricsfixture\.sh$
lyrics||^quickshell/Modules/(Lyrics[A-Za-z]*|NowPlayingView|FullView[A-Za-z]*|PaneSwap)\.qml$|^quickshell/Services/LyricsController\.qml$|^quickshell/Common/LyricsModel\.js$|^scripts/headless/lyricsfixture\.sh$|^core/internal/lyrics/
pressplay||^quickshell/Modules/(NowPlaying[A-Za-z]*|FullView[A-Za-z]*)\.qml$|^quickshell/Common/(Theme|PlayerMetrics)\.qml$|^dux-qml-common$
navcards||^quickshell/Modules/Settings/(NavStyleCards|PictureCards|PagesSettings)\.qml$|^quickshell/Common/SettingsMetrics\.qml$
reorder||^quickshell/Modules/Settings/(PagesSettings|NavStyleCards|PictureCards|PictureChoiceRow|MenuEntryPicture|RowsMenusPage|TypeButtons)\.qml$|^quickshell/Modules/RowsMenusEditor\.qml$|^quickshell/Common/NavLayout\.js$|^quickshell/Widgets/D(InstanceRow|BrandIcon)\.qml$|^dux-qml-common$
slimdown||^quickshell/Common/(SettingsData|StyleSource|UiConfig)\.qml$|^quickshell/Common/(Layouts|NavLayout)\.js$|^quickshell/Modules/(Router|Snackbar)\.qml$|^core/internal/settings/
restart|YTM=1|^core/cmd/dmusic/(restart|daemon|commands)\.go$|^core/internal/player/(player|ahead|backend|continue|events|feed|loading|options|plays|queueedit|seek|sleep|start|status|transport|volume|output)\.go$|^core/internal/devices/|^core/internal/window/window\.go$|^core/internal/ipc/server\.go$
smoke||^core/internal/window/window\.go$|^core/cmd/dmusic/qs\.go$|^core/internal/qtruntimeembed/|^core/Makefile$|^dux-qt-runtime$
'
# the scenarios with a "# headless-alone" line measure frame gaps and click timing, which a loaded machine fails: they
# run first, one at a time (run.sh also gives them every machine-wide session slot)
ALONE=" $(cd "$here" && grep -l '^# headless-alone' ./*.sh | sed 's|^\./||; s|\.sh$||' | tr '\n' ' ')"
# scenario|legs: feel as three sessions at once instead of one that takes 6 minutes
SHARDS='
feel|tabs dialog speed hidden floating
feel|idle pages shelf
feel|trackchange press menu rail queue
'
# a change here runs every scenario
HARNESS='^scripts/headless/(run\.sh|session\.sh|lib\.sh|slots\.sh|audio\.sh|sweep\.sh|fakesubsonic\.py|fakeytmusic\.py|ptr\.c|vp\.xml)$'
# UI code no row names runs one scenario that loads the whole window and fails on QML errors
FALLBACK_RE='^quickshell/(Modules|Widgets|Common|Services|Shaders)/|^quickshell/shell\.qml$'
FALLBACK=home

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

case "${1:-}" in
all) picked=("${names[@]}") ;;
affected) pick_affected "${2:-}" ;;
*) echo "usage: sweep.sh all | affected [base]"; exit 2 ;;
esac

[ -n "${DRY:-}" ] && exit 0
jobs=${JOBS:-4}
results=$(mktemp -d /tmp/dphs.XXXXXX)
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
    env "${env[@]}" "$here/run.sh" "$here/$s.sh" >"$results/$r.log" 2>&1
    rc=$?
    printf '%s %s %s\n' "$rc" "$((SECONDS - start))" "$(sed -n 's/^output: //p' "$results/$r.log")" >"$results/$r.res"
}
for r in "${runs[@]}"; do
    case "$ALONE" in *" $(base "$r") "*) runone "$r" ;; esac
done
for r in "${runs[@]}"; do
    case "$ALONE" in *" $(base "$r") "*) continue ;; esac
    while [ "$(jobs -rp | wc -l)" -ge "$jobs" ]; do wait -n; done
    runone "$r" &
done
wait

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
