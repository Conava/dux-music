#!/usr/bin/env bash
# Runs headless scenarios, several at a time. usage: sweep.sh affected [base] | all
# all: every scenario in the table below, JOBS at a time (default 8).
# affected: the scenarios whose row matches a file changed since BASE (default: the merge-base with origin/master),
# counting uncommitted and untracked files.
# DRY=1 only prints the pick.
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

# scenario | environment | ERE over changed paths: only what the scenario is about (each script's header says what it
# checks), never the window chrome every scenario loads; slowest first
TABLE='
fullview||^quickshell/Modules/(NowPlayingView|NowPlayingZone|FullView[A-Za-z]*|PaneSwap)\.qml$|^quickshell/Modules/Settings/(NowPlayingSettings|FullViewCards|FullViewPreview|SurfaceCard|PictureCards)\.qml$
keys||^quickshell/Common/(EscapeStack|Shortcuts)\.js$|^quickshell/Common/(Shortcuts)\.qml$|^quickshell/Modules/(EscapeLayer|VolumePanel|MediaVolumeSlider)\.qml$|^quickshell/Modules/Settings/(ShortcutsPage)\.qml$|^quickshell/Widgets/(DKeySequenceField)\.qml$
ytmusic|YTM=1|^core/internal/source/ytmusic/|^core/internal/remux/|^quickshell/Modules/(ExplorePage|ExploreTags|TagSection|TagChip|TileRow|CatalogSearchPage|ServiceShelfPage|ArtistSongsPage|ArtistReleasesPage|ArtistSortButton)\.qml$|^quickshell/Services/(OnlineCatalogService)\.qml$|^quickshell/Services/(Releases)\.js$
player||^quickshell/Modules/(MediaSeekbar|NowPlayingBar|FloatingPlayer|FloatingFill|NowPlayingElement|PlayerArt|MediaSubtitle|PositionHold|QueueList)\.qml$|^quickshell/Common/(PlayerFill|FloatingFit|AutoPanel|Overflow|SeekTrack)\.js$|^quickshell/Services/(PositionClock)\.js$|^core/internal/player/(player|transport|seek|queueedit|status|feed|volume|sleep|start)\.go$
setup|YTM=1|^quickshell/Modules/Setup/|^quickshell/Common/(Setup|ServiceOffer)\.js$|^quickshell/Modules/Settings/(ServiceOfferModel|OfferShelfRow|ServiceToggleRow)\.qml$|^core/cmd/dmusic/register_system\.go$
pages|SERVER=1|^quickshell/Modules/(AlbumPage|ArtistPage|DetailHero|DetailTop|DetailLayout|BrowsePage|LibraryHomePage|SourcesPage|SeeAllTile|SeeAllTarget)\.qml$
lyrics||^quickshell/Modules/(Lyrics[A-Za-z]*|PacedMotion)\.qml$|^quickshell/Services/(LyricsController|MotionPace)\.qml$|^quickshell/Common/(LyricsModel)\.js$|^scripts/headless/lyricsfixture\.sh$|^core/internal/lyrics/[a-z_]+\.go$|^quickshell/Shaders/(frag/lyrics_fill\.frag|qsb/lyrics_fill\.frag\.qsb)$
servererrors|SERVER=1|^core/internal/source/(media|emptied)\.go$|^core/internal/source/(subsonic|jellyfin)/reply\.go$|^core/internal/cache/broken\.go$|^core/internal/holdoff/|^core/internal/library/(reply|empty)\.go$|^core/internal/player/asked\.go$|^quickshell/Common/(NoticeQueue)\.js$
german|SERVER=1|^quickshell/translations/|^quickshell/Common/(I18n)\.qml$
home|YTM=1|^quickshell/Modules/(HomePage|Shelf|ShelfHeader|ShelfOutline|SpeedDialShelf|GenreChipsShelf)\.qml$|^core/internal/library/recent\.go$|^scripts/headless/seedplays\.py$
navstyles||^quickshell/Common/(NavFit|NavLayout)\.js$|^quickshell/Widgets/(DFlexibleNavigationBar|DExpandedRail|DBrandIcon)\.qml$|^quickshell/Modules/Settings/(NavStyleCards|PagesSettings)\.qml$
mini||^quickshell/Modules/(Mini[A-Za-z]*|PlaylistPickList|AddToPlaylistDialog|DisconnectedState)\.qml$|^core/internal/ipc/app\.go$
pick|YTM=1|^quickshell/Services/(PickGate)\.js$|^quickshell/Services/(PlayerService)\.qml$|^core/internal/player/(queue|refs)\.go$
feed|YTM=1|^quickshell/Modules/(AddShelfSheet|FeedShelves|HomePage|LibraryHomePage|LibrarySections|ServiceShelfPage|SkeletonShelf)\.qml$|^core/internal/player/(radio|feed)\.go$|^scripts/headless/feed\.sh$
playlistorder|SERVER=1|^quickshell/Modules/(PlaylistPage|PlaylistDrag|TrackDropArea)\.qml$|^quickshell/Services/(PlaylistEdits)\.js$
menus||^quickshell/Modules/(MediaMenu|ItemMenu)\.qml$|^quickshell/Widgets/(DMenu)\.qml$
library|SERVER=1|^quickshell/Modules/(SourcesPage|PageFab)\.qml$|^quickshell/Modules/Settings/(LibrariesSettings|LibraryPage|LibraryServerDialog)\.qml$|^quickshell/Services/(Replies)\.js$|^core/internal/ipc/library\.go$|^core/internal/source/conflicts\.go$|^core/internal/library/(manager|availability|notify|scan|rescan|update|fingerprint|sessions)\.go$
refused|YTM=1|^core/internal/player/(goon|blocked|continue)\.go$|^core/internal/source/ytmusic/stream/refusal\.go$
ytmaccounts|YTM=1|^core/internal/source/ytmusic/(accounts|innertube/accounts)\.go$|^quickshell/Modules/Settings/(Account(Row|Choices))\.qml$
playlistimport|SERVER=1 YTM=1|^quickshell/Modules/(Import[A-Za-z]*|Folder[A-Za-z]*)\.qml$|^quickshell/Services/(ImportService)\.qml$|^core/internal/(match|playlists)/|^core/cmd/dmusic/register_playlists\.go$
scroll||^quickshell/Modules/(PageScroll)\.qml$|^quickshell/Common/(WheelInput)\.js$|^scripts/headless/seedplays\.py$
appearance||^quickshell/Common/(Scheme|StockTheme|CustomTheme)\.js$|^quickshell/Common/(StyleSource|ShellStyleSource|ArtColors)\.qml$|^quickshell/Services/(PortalService)\.qml$|^quickshell/Modules/Settings/(AppearanceSettings|SeedSwatches|ThemeCards|TitleBarsRow|WindowLayoutRow)\.qml$
download|SERVER=1|^scripts/headless/transfer\.sh$|^quickshell/Modules/(KeepButton|SaveActions|TransferMark|SavePicker)\.qml$|^quickshell/Services/(TransferService|TransferWatch|SaveService)\.qml$|^quickshell/Services/(Transfer)\.js$
corners||^quickshell/Modules/Settings/([A-Za-z]*(Settings|Page)|Settings(Section|Group|Row|View))\.qml$|^quickshell/scripts/settings_index\.py$
sharing|YTM=1|^quickshell/Modules/(DuplicatesDialog|PlaylistSharingDialog)\.qml$|^core/internal/ipc/duplicates\.go$|^core/internal/source/ytmusic/writer\.go$|^scripts/headless/transfer\.sh$
addserver|SERVER=1|^quickshell/Modules/Settings/(LibraryDialog|ServerSignIn)\.qml$|^core/internal/source/(jellyfin|subsonic)/|^core/internal/library/(add|probe|reasons)\.go$
backup||^quickshell/Modules/Settings/(RestoreDialog)\.qml$|^quickshell/Services/(BackupService)\.qml$|^quickshell/Services/(Backup)\.js$|^core/internal/backup/|^core/cmd/dmusic/register_backup\.go$|^core/internal/library/backup\.go$
servers|SERVER=1|^quickshell/Modules/Settings/(ConnectionCard|ConnectionDialog)\.qml$|^quickshell/Modules/(ContinueCard)\.qml$|^core/internal/(reach|queuesync|link)/|^core/internal/player/reconnect\.go$
builtin|DMUSIC_BACKEND=builtin|^core/internal/player/(backend|engine/engine)\.go$|^quickshell/Services/(OutputService|OutputWatch)\.qml$|^quickshell/Modules/Settings/(DevicesSettings)\.qml$
latinlyrics||^core/internal/lyrics/(latin/|embedded\.go$)|^core/internal/source/local/lyrics\.go$
ytmkeep|YTM=1|^core/internal/library/renew\.go$|^core/internal/source/ytmusic/stream/(stale|resolver|ytdlp)\.go$
ytmflatpak|YTM=1 FLATPAK_ID=dev.duxlabs.music|^quickshell/Modules/Settings/(BrowserAccessDialog)\.qml$|^core/internal/browsersession/window\.go$|^scripts/headless/fakebrowser\.py$
ytmsetup|YTM=1|^quickshell/Modules/(ServiceSetupCard)\.qml$|^quickshell/Modules/Settings/(SessionSignIn|PagesOffer|ServiceOfferModel|OfferShelfRow|CommandBox|SignInBadge)\.qml$|^quickshell/Common/(SignIn)\.js$|^core/internal/browsersession/|^core/internal/ipc/(signin|signinwindow)\.go$|^scripts/headless/fakebrowser\.py$
appsearch|SERVER=1|^quickshell/Modules/(SearchPage|ScopedSearch)\.qml$|^quickshell/Modules/Settings/(SettingsSearch(Index)?)\.(qml|js)$
ytmusicdata|YTM=1|^core/internal/source/source\.go$|^core/internal/library/(options|favorites|follows|writes|items|links)\.go$|^core/internal/ipc/(catalog|pageshape|favorite)\.go$|^core/internal/saverules/scope\.go$|^core/internal/metrolist/
downloads|SERVER=1|^quickshell/Modules/Settings/(DownloadsSettings|DownloadedTracks|OfflineRuleDialog|OfflineItemPicker|SaveRuleDialog)\.qml$|^quickshell/Services/(CacheService|CacheWatch|FilesService)\.qml$|^quickshell/Services/(Rules)\.js$|^quickshell/Modules/(PathPicker)\.qml$|^core/internal/(cache|saverules|transfer)/
copies|SERVER=1 YTM=1|^core/internal/library/(copies|streams)\.go$|^core/internal/player/(entry|loading)\.go$
restart|YTM=1|^core/cmd/dmusic/(restart|daemon|commands)\.go$|^core/internal/ipc/server\.go$
codecs|DMUSIC_BACKEND=builtin|^core/internal/player/engine/|^core/internal/container/|^core/internal/source/local/(tags|container|details)\.go$
castdevices|CAST=1|^core/internal/cast/|^core/cmd/dmusic/register_cast\.go$|^quickshell/Modules/(DeviceButton|DeviceList|DevicePickerDialog)\.qml$
editing||^quickshell/Modules/(ShelfEditFrame|AddShelfSheet|PageEditor)\.qml$|^quickshell/Common/(EditSnapshot)\.js$
sorting||^quickshell/Modules/(BrowseList|TrackSortButton|TrackListHeaderRow)\.qml$
tracklist||^quickshell/Modules/(TrackList|TrackRow|RowEnd|SearchBox)\.qml$|^quickshell/Common/(RowModel)\.qml$|^quickshell/Common/(ColumnDrag)\.js$|^core/internal/library/(paging|store|search)\.go$|^scripts/headless/headercheck\.py$
equalizer|DMUSIC_BACKEND=builtin|^core/internal/devices/|^core/internal/settings/(equalizer|eqfile)\.go$|^core/cmd/dmusic/register_desktop\.go$|^quickshell/Modules/Settings/(EqualizerCard|EqPresetDropdown)\.qml$
startup||^quickshell/Modules/Settings/(PagesSettings)\.qml$|^quickshell/Common/(NavLayout)\.js$
pressplay||^quickshell/Modules/(PlayButtons|NowPlayingBar|FloatingPlayer)\.qml$
upgrade||^quickshell/Common/(Upgrade|LayoutMigrations)\.js$|^core/internal/settings/[a-z]+\.go$
smoke||^core/internal/window/window\.go$|^core/cmd/dmusic/qs\.go$|^core/internal/qtruntimeembed/|^core/Makefile$|^dux-qt-runtime$|^quickshell/Services/(DaemonBridge|Log|WindowRuleService)\.qml$|^quickshell/Common/(Paths)\.qml$
outputrestore|DMUSIC_BACKEND=builtin|^core/internal/player/(mpv|output)\.go$|^core/internal/player/engine/pulse\.go$|^core/internal/devices/pipewire\.go$
clearsync|SERVER=1|^scripts/headless/clearsync\.sh$|^core/internal/library/(catalog|catalog_store)\.go$|^core/internal/cache/(cover|sync)\.go$
sysvol|DMUSIC_BACKEND=builtin|^core/internal/sysvol/|^core/cmd/dmusic/register_volume\.go$
'
# a change to the harness runs one scenario per kind of environment
HARNESS='^scripts/headless/(run\.sh|session\.sh|lib\.sh|slots\.sh|outputs\.sh|timing\.sh|audio\.sh|sweep\.sh|ptr\.c|vp\.xml)$'
HARNESS_SET="smoke tracklist appsearch ytmkeep builtin castdevices"
# UI code no row names runs one scenario that opens the window, visits the main pages and fails on QML errors
FALLBACK_RE='^quickshell/(Modules|Widgets|Common|Services|Shaders)/|^quickshell/shell\.qml$|^dux-qml-common$'
FALLBACK=smoke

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
    local files fake
    files=$( (git -C "$repo" diff --name-only "$base"; git -C "$repo" ls-files -o --exclude-standard) | sort -u)
    while IFS= read -r f; do
        [ -n "$f" ] || continue
        hit=
        if [[ $f =~ $HARNESS ]]; then
            for s in $HARNESS_SET; do add "$s" "$f"; done
            continue
        fi
        # a fake server: every scenario that runs against it
        case $f in
        scripts/headless/fakesubsonic.py) fake=SERVER=1 ;;
        scripts/headless/fakeytmusic.py) fake=YTM=1 ;;
        scripts/headless/fakecast.py) fake=CAST=1 ;;
        *) fake= ;;
        esac
        for r in "${rows[@]}"; do
            IFS='|' read -r s env res <<<"$r"
            if [[ $f == "scripts/headless/$s.sh" ]] || [[ $f =~ $res ]] || [[ -n $fake && " $env " == *" $fake "* ]]; then
                add "$s" "$f"
                hit=1
            fi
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
all)
    picked=("${names[@]}")
    [ -n "${DRY:-}" ] && printf '  %s\n' "${picked[@]}"
    ;;
affected) pick_affected "${2:-}" ;;
*) echo "usage: sweep.sh affected [base] | all"; exit 2 ;;
esac

[ -n "${DRY:-}" ] && exit 0
jobs=${JOBS:-8}
. "$here/outputs.sh"
sweeps="$(output_root)/$(basename "$repo")/sweeps"
results="$sweeps/$(date +%Y%m%d-%H%M%S)-$$"
mkdir -p "$results/scripts" && proc_id $$ >"$results/$MARK" || exit 1
# every run of this sweep uses the scripts as they are now
cp -a "$here/." "$results/scripts/"
runone() { # scenario
    local s=$1 env=() row rc took
    for row in "${rows[@]}"; do [ "${row%%|*}" = "$s" ] && read -ra env <<<"$(cut -d'|' -f2 <<<"$row")"; done
    env HEADLESS_REPO="$repo" "${env[@]}" "$results/scripts/run.sh" "$results/scripts/$s.sh" >"$results/$s.log" 2>&1
    rc=$?
    took=$(sed -n 's/^took: //p' "$results/$s.log" | tail -1)
    printf '%s %s %s\n' "$rc" "${took:-0}" "$(sed -n 's/^output: //p' "$results/$s.log" | tail -1)" >"$results/$s.res"
}
began=$SECONDS
for s in "${picked[@]}"; do
    while [ "$(jobs -rp | wc -l)" -ge "$jobs" ]; do wait -n; done
    runone "$s" &
done
wait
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
for r in "${picked[@]}"; do
    read -r rc secs out <"$results/$r.res"
    res=ok
    # slow still passes
    [ "$secs" -gt 90 ] && res=slow
    [ "$rc" = 0 ] || { res=FAIL; fail=1; }
    printf '%-12s %-6s %5s  %s\n' "$r" "$res" "$secs" "${out:-(see $results/$r.log)}"
done
echo "wall time: $((SECONDS - began)) s"
echo "logs: $results"
exit $fail
}
